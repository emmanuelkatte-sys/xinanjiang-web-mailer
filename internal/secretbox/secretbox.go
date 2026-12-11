// Package secretbox 负责落库敏感字段（SMTP 密码、DKIM 私钥）的静态加密。
//
// 主密钥来源优先级：
//  1. 环境变量 XJ_MASTER_KEY（32 字节，base64 或 hex 编码）
//  2. 数据目录下的 master.key（不存在时首次运行自动生成，0600）
//
// 加密算法为 AES-256-GCM，随机 nonce 前置，输出 base64。
// 密文带版本前缀 "v1:"，便于将来轮换算法。
package secretbox

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

const (
	envKey     = "XJ_MASTER_KEY"
	keyFile    = "master.key"
	cipherPref = "v1:"
)

// Box 是持有 AEAD 的封装。
type Box struct {
	aead cipher.AEAD
}

// ErrNoKey 表示主密钥缺失或长度非法。
var ErrNoKey = errors.New("secretbox: 主密钥缺失或长度非法（需要 32 字节）")

// Open 从环境变量或 keyPath 加载/生成主密钥。
func Open(keyPath string) (*Box, error) {
	key, err := loadKey(keyPath)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("secretbox: 初始化 AES 失败: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("secretbox: 初始化 GCM 失败: %w", err)
	}
	return &Box{aead: aead}, nil
}

func loadKey(keyPath string) ([]byte, error) {
	if raw := strings.TrimSpace(os.Getenv(envKey)); raw != "" {
		if b, err := decodeKey(raw); err == nil {
			return b, nil
		}
		return nil, ErrNoKey
	}
	if keyPath == "" {
		keyPath = filepath.Join("data", keyFile)
	}
	if b, err := os.ReadFile(keyPath); err == nil {
		return decodeKey(strings.TrimSpace(string(b)))
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("secretbox: 读取主密钥失败: %w", err)
	}

	// 首次运行：生成并落盘。
	if err := os.MkdirAll(filepath.Dir(keyPath), 0o700); err != nil {
		return nil, fmt.Errorf("secretbox: 创建密钥目录失败: %w", err)
	}
	key := make([]byte, 32)
	if _, err := rand.Read(key); err != nil {
		return nil, fmt.Errorf("secretbox: 生成主密钥失败: %w", err)
	}
	enc := base64.StdEncoding.EncodeToString(key)
	if err := os.WriteFile(keyPath, []byte(enc+"\n"), 0o600); err != nil {
		return nil, fmt.Errorf("secretbox: 写入主密钥失败: %w", err)
	}
	return key, nil
}

func decodeKey(raw string) ([]byte, error) {
	if b, err := base64.StdEncoding.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	if b, err := hex.DecodeString(raw); err == nil && len(b) == 32 {
		return b, nil
	}
	return nil, ErrNoKey
}

// Seal 加密明文，返回带版本前缀的 base64 密文。空明文返回空串。
func (b *Box) Seal(plain string) (string, error) {
	if plain == "" {
		return "", nil
	}
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return "", fmt.Errorf("secretbox: 生成 nonce 失败: %w", err)
	}
	out := b.aead.Seal(nonce, nonce, []byte(plain), nil)
	return cipherPref + base64.StdEncoding.EncodeToString(out), nil
}

// Open 解密 Seal 的输出。兼容未加密的历史明文（无前缀时原样返回）。
func (b *Box) Open(sealed string) (string, error) {
	if sealed == "" {
		return "", nil
	}
	if !strings.HasPrefix(sealed, cipherPref) {
		return sealed, nil
	}
	raw, err := base64.StdEncoding.DecodeString(strings.TrimPrefix(sealed, cipherPref))
	if err != nil {
		return "", fmt.Errorf("secretbox: 密文编码非法: %w", err)
	}
	ns := b.aead.NonceSize()
	if len(raw) < ns {
		return "", errors.New("secretbox: 密文长度非法")
	}
	plain, err := b.aead.Open(nil, raw[:ns], raw[ns:], nil)
	if err != nil {
		return "", fmt.Errorf("secretbox: 解密失败（主密钥不匹配？）: %w", err)
	}
	return string(plain), nil
}
