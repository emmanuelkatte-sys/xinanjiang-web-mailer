// Command web 是 Web API 与前端服务入口。
package main

import (
	"context"
	"crypto/rand"
	"embed"
	"encoding/base64"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/api"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/queue"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/secretbox"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
)

//go:embed all:web
var webFS embed.FS

const version = "0.1.0"

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "监听地址")
	dataDir := flag.String("data", "data", "数据目录（数据库与主密钥）")
	dbPath := flag.String("db", "", "数据库文件路径（默认 <data>/app.db）")
	logLevel := flag.String("log", "info", "日志级别：debug/info/warn/error")
	flag.Parse()

	level := slog.LevelInfo
	switch strings.ToLower(*logLevel) {
	case "debug":
		level = slog.LevelDebug
	case "warn":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	}
	logger := slog.New(slog.NewTextHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	if err := os.MkdirAll(*dataDir, 0o700); err != nil {
		logger.Error("创建数据目录失败", "err", err)
		os.Exit(1)
	}

	box, err := secretbox.Open(filepath.Join(*dataDir, "master.key"))
	if err != nil {
		logger.Error("初始化主密钥失败", "err", err)
		os.Exit(1)
	}

	dsn := *dbPath
	if dsn == "" {
		dsn = filepath.Join(*dataDir, "app.db")
	}
	db, err := store.Open(dsn, box)
	if err != nil {
		logger.Error("初始化数据库失败", "err", err)
		os.Exit(1)
	}
	defer db.Close()

	if err := bootstrapAdmin(db, logger); err != nil {
		logger.Error("初始化管理员失败", "err", err)
		os.Exit(1)
	}

	hub := queue.NewHub()
	dispatcher := queue.New(db, hub)

	static, err := fs.Sub(webFS, "web")
	if err != nil {
		logger.Error("加载前端资源失败", "err", err)
		os.Exit(1)
	}

	srv := api.New(db, dispatcher, logger, version, http.FS(static))
	httpServer := &http.Server{
		Addr:              *addr,
		Handler:           srv.Routes(),
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       0, // SSE 需要长连接
		WriteTimeout:      0,
		IdleTimeout:       120 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	go func() {
		logger.Info("Web 端已启动", "addr", *addr, "version", version)
		fmt.Printf("\n  打开 http://%s\n\n", *addr)
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			logger.Error("HTTP 服务退出", "err", err)
			stop()
		}
	}()

	<-ctx.Done()
	logger.Info("正在关闭…")
	dispatcher.Shutdown()
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	_ = httpServer.Shutdown(shutdownCtx)
	_ = db.PurgeSessions(context.Background())
	logger.Info("已退出")
}

// bootstrapAdmin 在空库时创建管理员账号。
//
// 密码优先取 XJ_ADMIN_PASSWORD，否则随机生成并打印一次。
func bootstrapAdmin(db *store.DB, logger *slog.Logger) error {
	n, err := db.CountUsers(context.Background())
	if err != nil {
		return err
	}
	if n > 0 {
		return nil
	}
	email := strings.TrimSpace(os.Getenv("XJ_ADMIN_EMAIL"))
	if email == "" {
		email = "admin@localhost"
	}
	password := os.Getenv("XJ_ADMIN_PASSWORD")
	generated := false
	if password == "" {
		pw := make([]byte, 12)
		if _, err := rand.Read(pw); err != nil {
			return err
		}
		password = base64.RawURLEncoding.EncodeToString(pw)
		generated = true
	}
	if _, err := db.CreateUser(context.Background(), email, "管理员", password, "admin"); err != nil {
		return err
	}
	if generated {
		fmt.Printf("\n  ════════════════════════════════════════════\n")
		fmt.Printf("   首次启动，已创建管理员账号\n")
		fmt.Printf("   邮箱：%s\n", email)
		fmt.Printf("   密码：%s\n", password)
		fmt.Printf("   （请登录后立即修改）\n")
		fmt.Printf("  ════════════════════════════════════════════\n\n")
	} else {
		logger.Info("已创建管理员账号", "email", email)
	}
	return nil
}
