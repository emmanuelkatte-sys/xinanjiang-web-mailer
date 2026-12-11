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
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/applock"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/queue"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/secretbox"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
)

//go:embed all:web
var webFS embed.FS

// version 由构建时注入：-ldflags "-X main.version=1.2.3"。
var version = "dev"

func main() {
	addr := flag.String("addr", "127.0.0.1:8080", "监听地址")
	dataDir := flag.String("data", "data", "数据目录（数据库与主密钥）")
	dbPath := flag.String("db", "", "数据库文件路径（默认 <data>/app.db）")
	logLevel := flag.String("log", "info", "日志级别：debug/info/warn/error")
	lockFile := flag.String("lock", "", "单实例锁文件（默认 <data>/xjweb.lock，置 none 关闭）")
	noRecover := flag.Bool("no-recover-tasks", false, "启动时不把残留的「运行中」任务标记为已停止")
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

	// 单实例锁：防止两个进程操作同一 SQLite 文件（工业级部署必须）
	if !strings.EqualFold(*lockFile, "none") {
		lp := *lockFile
		if lp == "" {
			lp = filepath.Join(*dataDir, "xjweb.lock")
		}
		lock, lerr := applock.Acquire(lp)
		if lerr != nil {
			logger.Error("获取单实例锁失败", "err", lerr, "path", lp)
			os.Exit(1)
		}
		defer lock.Release()
		logger.Info("已获得单实例锁", "path", lp)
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

	// 启动纠偏：进程被杀/重启后，数据库里可能残留「运行中」任务
	if !*noRecover {
		if n, rerr := db.ResetRunningTasks(context.Background()); rerr != nil {
			logger.Warn("纠偏运行中任务失败", "err", rerr)
		} else if n > 0 {
			logger.Warn("已把残留的运行中任务标记为已停止", "count", n)
		}
		if n, rerr := db.ResetSendingItems(context.Background()); rerr != nil {
			logger.Warn("纠偏发送中明细失败", "err", rerr)
		} else if n > 0 {
			logger.Warn("已把卡在发送中的明细退回待发", "count", n)
		}
	}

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
