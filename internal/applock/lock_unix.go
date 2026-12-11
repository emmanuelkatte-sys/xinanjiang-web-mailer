//go:build unix

// Package applock 提供跨平台单实例锁：同一数据目录只允许一个进程持有。
//
// Linux/macOS/BSD 用 flock（进程退出自动释放，崩溃不会留下死锁），
// Windows 用 LockFileEx。
package applock

import (
	"fmt"
	"os"
	"syscall"
)

// Lock 是持有中的文件锁。
type Lock struct {
	f *os.File
}

// Acquire 以非阻塞方式获取独占锁；已被占用时返回错误。
func Acquire(path string) (*Lock, error) {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("数据目录已被另一个实例占用（%s）", path)
	}
	// 写入当前 PID，便于运维定位
	_ = f.Truncate(0)
	_, _ = f.WriteAt([]byte(fmt.Sprintf("%d\n", os.Getpid())), 0)
	return &Lock{f: f}, nil
}

// Release 释放锁（幂等）。
func (l *Lock) Release() {
	if l == nil || l.f == nil {
		return
	}
	_ = syscall.Flock(int(l.f.Fd()), syscall.LOCK_UN)
	_ = l.f.Close()
	l.f = nil
}
