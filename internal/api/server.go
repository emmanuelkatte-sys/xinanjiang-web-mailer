// Package api 提供 HTTP 接口、鉴权、SSE 进度与静态前端。
package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	charsetpkg "github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/charset"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/monitor"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/queue"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
)

// Server 汇聚依赖。
type Server struct {
	DB      *store.DB
	Queue   *queue.Dispatcher
	Log     *slog.Logger
	Version string
	// Static 是嵌入的前端文件系统（可为空，此时只提供 API）。
	Static http.FileSystem
}

// New 构造。
func New(db *store.DB, q *queue.Dispatcher, log *slog.Logger, version string, static http.FileSystem) *Server {
	return &Server{DB: db, Queue: q, Log: log, Version: version, Static: static}
}

// Routes 注册全部路由。
func (s *Server) Routes() http.Handler {
	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(middleware.RealIP)
	r.Use(s.recoverer)
	r.Use(s.requestLogger)
	r.Use(middleware.Timeout(120 * time.Second))

	r.Route("/api", func(r chi.Router) {
		r.Post("/login", s.handleLogin)
		r.Post("/logout", s.handleLogout)
		r.Get("/health", s.handleHealth)
		r.Get("/readyz", s.handleReadyz)
		r.Get("/metrics", s.handleMetrics)

		r.Group(func(r chi.Router) {
			r.Use(s.requireAuth)

			r.Get("/me", s.handleMe)

			// 设置
			r.Get("/settings", s.handleGetSettings)
			r.Put("/settings", s.handlePutSettings)

			// 邮局
			r.Get("/smtp-accounts", s.handleListAccounts)
			r.Post("/smtp-accounts", s.handleSaveAccount)
			r.Put("/smtp-accounts/{id}", s.handleSaveAccount)
			r.Post("/smtp-accounts/import", s.handleImportAccounts)
			r.Post("/smtp-accounts/toggle", s.handleToggleAccounts)
			r.Post("/smtp-accounts/delete", s.handleDeleteAccounts)
			r.Post("/smtp-accounts/clear", s.handleClearAccounts)
			r.Post("/smtp-accounts/reset", s.handleResetAccounts)
			r.Post("/smtp-accounts/{id}/test", s.handleTestAccount)
			r.Post("/relay-probe", s.handleRelayProbe)

			// 代理池
			r.Get("/proxies", s.handleListProxies)
			r.Post("/proxies/import", s.handleImportProxies)
			r.Post("/proxies/toggle", s.handleToggleProxies)
			r.Post("/proxies/delete", s.handleDeleteProxies)

			// HELO 域名池
			r.Get("/helo-domains", s.handleListHELODomains)
			r.Post("/helo-domains/import", s.handleImportHELODomains)
			r.Post("/helo-domains/delete", s.handleDeleteHELODomains)

			// DKIM
			r.Get("/dkim-keys", s.handleListDKIM)
			r.Post("/dkim-keys", s.handleSaveDKIM)
			r.Delete("/dkim-keys/{id}", s.handleDeleteDKIM)

			// 邮件头
			r.Get("/headers", s.handleListHeaders)
			r.Post("/headers", s.handleSaveHeader)
			r.Put("/headers/{id}", s.handleSaveHeader)
			r.Delete("/headers/{id}", s.handleDeleteHeader)

			// 模板
			r.Get("/templates", s.handleListTemplates)
			r.Post("/templates", s.handleSaveTemplate)
			r.Get("/templates/{id}", s.handleGetTemplate)
			r.Put("/templates/{id}", s.handleSaveTemplate)
			r.Delete("/templates/{id}", s.handleDeleteTemplate)
			r.Post("/templates/{id}/attachments", s.handleUploadAttachment)
			r.Delete("/templates/{id}/attachments/{aid}", s.handleDeleteAttachment)

			// 收件人列表
			r.Get("/lists", s.handleListLists)
			r.Post("/lists", s.handleSaveList)
			r.Delete("/lists/{id}", s.handleDeleteList)
			r.Get("/lists/{id}/recipients", s.handleListRecipients)
			r.Post("/lists/{id}/recipients", s.handleImportRecipients)
			r.Post("/lists/{id}/recipients/upload", s.handleUploadRecipients)
			r.Post("/lists/{id}/reset", s.handleResetList)

			// 任务
			r.Get("/tasks", s.handleListTasks)
			r.Post("/tasks", s.handleCreateTask)
			r.Get("/tasks/{id}", s.handleGetTask)
			r.Get("/tasks/{id}/events", s.handleTaskEvents)
			r.Post("/tasks/{id}/start", s.handleTaskStart)
			r.Post("/tasks/{id}/pause", s.handleTaskPause)
			r.Post("/tasks/{id}/resume", s.handleTaskResume)
			r.Post("/tasks/{id}/stop", s.handleTaskStop)
			r.Get("/tasks/{id}/logs", s.handleTaskLogs)
			r.Get("/tasks/{id}/export/{kind}", s.handleTaskExport)
			r.Post("/tasks/{id}/reset", s.handleTaskReset)

			// 探测
			r.Get("/probes", s.handleListProbes)
			r.Post("/probes", s.handleCreateProbe)
			r.Get("/probes/{id}", s.handleGetProbe)
			r.Get("/probes/{id}/export", s.handleExportProbe)

			// 审计与用户
			r.Get("/audit", s.handleListAudit)
			r.Get("/users", s.handleListUsers)
			r.Post("/users", s.handleCreateUser)
			r.Post("/users/{id}/password", s.handleSetUserPassword)
			r.Post("/users/{id}/disabled", s.handleSetUserDisabled)

			r.Get("/meta", s.handleMeta)
			r.Get("/monitor", s.handleMonitor)
		})
	})

	// 前端
	r.NotFound(s.serveSPA)
	r.Get("/*", s.serveSPA)
	return r
}

// ── 工具 ──

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(code)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	_ = enc.Encode(v)
}

func writeErr(w http.ResponseWriter, code int, msg string) {
	writeJSON(w, code, map[string]any{"error": msg})
}

// mustJSON 序列化，失败时返回空对象字面量。
func mustJSON(v any) []byte {
	raw, err := json.Marshal(v)
	if err != nil {
		return []byte(`{}`)
	}
	return raw
}

// readJSON 读取请求体并限制大小。
func readJSON(r *http.Request, v any) error {
	defer r.Body.Close()
	dec := json.NewDecoder(io.LimitReader(r.Body, 8<<20))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	return nil
}

// handleHealth 是免鉴权探活。
func (s *Server) handleHealth(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{"ok": true, "version": s.Version, "at": time.Now().Unix()})
}

// handleReadyz 是就绪探针：数据库可 ping 才算就绪（k8s readinessProbe / LB 健康检查用）。
func (s *Server) handleReadyz(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 3*time.Second)
	defer cancel()
	if err := s.DB.Ping(ctx); err != nil {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = w.Write([]byte("db: " + err.Error() + "\n"))
		return
	}
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write([]byte("ready\n"))
}

// handleMetrics 输出 Prometheus 文本格式指标（无需鉴权，建议只在内网暴露）。
func (s *Server) handleMetrics(w http.ResponseWriter, r *http.Request) {
	sample := monitor.Read()
	m, err := s.DB.MetricsSnapshot(r.Context())

	w.Header().Set("Content-Type", "text/plain; version=0.0.4; charset=utf-8")
	var b strings.Builder
	line := func(format string, args ...any) { fmt.Fprintf(&b, format+"\n", args...) }
	help := func(name, typ, desc string) {
		line("# HELP %s %s", name, desc)
		line("# TYPE %s %s", name, typ)
	}

	help("xj_uptime_seconds", "gauge", "进程运行时长（秒）")
	line("xj_uptime_seconds %d", monitor.UptimeSeconds())
	help("xj_cpu_percent", "gauge", "本进程 CPU 占用百分比")
	line("xj_cpu_percent %.2f", sample.CPUPercent)
	help("xj_mem_mb", "gauge", "进程内存（MB）")
	line("xj_mem_mb %.2f", sample.MemMB)
	help("xj_build_info", "gauge", "构建信息，值恒为 1")
	line("xj_build_info{version=%q} 1", s.Version)

	help("xj_tasks", "gauge", "按状态统计的任务数")
	for st, n := range m.TasksByState {
		line("xj_tasks{state=%q} %d", st, n)
	}
	help("xj_task_items", "gauge", "按状态统计的投递明细数")
	for st, n := range m.ItemsByState {
		line("xj_task_items{state=%q} %d", st, n)
	}
	help("xj_queue_depth", "gauge", "待发明细总数")
	line("xj_queue_depth %d", m.QueueDepth)
	help("xj_smtp_accounts", "gauge", "邮局总数与启用数")
	line("xj_smtp_accounts{state=\"all\"} %d", m.Accounts)
	line("xj_smtp_accounts{state=\"enabled\"} %d", m.AccountsActive)
	help("xj_users", "gauge", "用户数")
	line("xj_users %d", m.Users)

	if err != nil {
		line("# 指标快照部分失败：%s", err.Error())
	}
	_, _ = w.Write([]byte(b.String()))
}

// handleMonitor 返回进程级 CPU / 内存采样（对齐原版 性能监控）。
func (s *Server) handleMonitor(w http.ResponseWriter, r *http.Request) {
	sample := monitor.Read()
	writeJSON(w, http.StatusOK, map[string]any{
		"cpu_percent": sample.CPUPercent,
		"mem_mb":      sample.MemMB,
		"uptime_s":    monitor.UptimeSeconds(),
		"at":          sample.At,
	})
}

// handleMeta 返回枚举与静态常量，供前端渲染表单。
func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"version":            s.Version,
		"modes":              []string{"邮局", "特快"},
		"helo_modes":         []string{"指定域名", "随机真域名", "随机文字域名", "文件域名"},
		"tls_modes":          []string{"无", "SSL", "StartTLS", "自动"},
		"encryptions":        []string{"无", "SSL", "StartTLS", "自动"},
		"utls_profiles":      []string{"随机", "Chrome", "Firefox", "Safari", "Edge", "iOS", "Android_11_OkHttp", "Chrome_PQ", "Go"},
		"states":             []string{"待发", "发送中", "成功", "失败", "不存在"},
		"task_states":        []string{"空闲", "运行中", "已暂停", "已停止", "已完成", "失败"},
		"probe_kinds":        []string{"caps", "jpcheck", "hostsfile", "quantumtest"},
		"export_kinds":       []string{"ok", "fail", "nosuch", "pending", "errors"},
		"header_bits":        headerBits(),
		"vars_help":          varsHelp(),
		"charsets":           charsetpkg.SupportedDetailed(),
		"transfer_encodings": charsetpkg.TransferEncodings(),
	})
}

// ── 中间件 ──

type ctxKey string

const (
	ctxUser ctxKey = "user"
	ctxIP   ctxKey = "ip"
)

func (s *Server) requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c, err := r.Cookie(sessionCookie)
		if err != nil || c.Value == "" {
			writeErr(w, http.StatusUnauthorized, "未登录")
			return
		}
		u, err := s.DB.SessionUser(r.Context(), c.Value)
		if err != nil {
			writeErr(w, http.StatusUnauthorized, "会话已失效，请重新登录")
			return
		}
		ctx := context.WithValue(r.Context(), ctxUser, u)
		ctx = context.WithValue(ctx, ctxIP, clientIP(r))
		next.ServeHTTP(w, r.WithContext(ctx))
	})
}

func currentUser(r *http.Request) store.User {
	u, _ := r.Context().Value(ctxUser).(store.User)
	return u
}

func clientIP(r *http.Request) string {
	if ip := r.Header.Get("X-Forwarded-For"); ip != "" {
		return strings.TrimSpace(strings.Split(ip, ",")[0])
	}
	host := r.RemoteAddr
	if i := strings.LastIndex(host, ":"); i > 0 {
		return host[:i]
	}
	return host
}

func (s *Server) requireAdmin(w http.ResponseWriter, r *http.Request) bool {
	u := currentUser(r)
	if !u.IsAdmin() {
		writeErr(w, http.StatusForbidden, "需要管理员权限")
		return false
	}
	return true
}

func (s *Server) recoverer(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		defer func() {
			if rec := recover(); rec != nil {
				s.Log.Error("panic", "path", r.URL.Path, "err", rec)
				writeErr(w, http.StatusInternalServerError, "服务内部错误")
			}
		}()
		next.ServeHTTP(w, r)
	})
}

func (s *Server) requestLogger(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		ww := middleware.NewWrapResponseWriter(w, r.ProtoMajor)
		next.ServeHTTP(ww, r)
		if strings.HasPrefix(r.URL.Path, "/api") {
			s.Log.Info("http", "method", r.Method, "path", r.URL.Path, "status", ww.Status(), "ms", time.Since(start).Milliseconds())
		}
	})
}

// audit 写审计，失败不影响主流程。
func (s *Server) audit(r *http.Request, action, target, payload string) {
	u := currentUser(r)
	var uid *int64
	if u.ID != 0 {
		id := u.ID
		uid = &id
	}
	ip, _ := r.Context().Value(ctxIP).(string)
	if err := s.DB.AddAudit(r.Context(), uid, action, target, payload, ip); err != nil {
		s.Log.Warn("audit failed", "err", err)
	}
}

// serveSPA 提供嵌入的前端；/api 前缀不参与回退。
func (s *Server) serveSPA(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/") {
		writeErr(w, http.StatusNotFound, "接口不存在")
		return
	}
	if s.Static == nil {
		writeErr(w, http.StatusNotFound, "前端未打包")
		return
	}
	clean := strings.TrimPrefix(r.URL.Path, "/")
	if clean != "" {
		if f, err := s.Static.Open(clean); err == nil {
			defer f.Close()
			if st, serr := f.Stat(); serr == nil && !st.IsDir() {
				http.ServeContent(w, r, clean, st.ModTime(), f)
				return
			}
		}
	}
	f, err := s.Static.Open("index.html")
	if err != nil {
		writeErr(w, http.StatusNotFound, "前端未打包")
		return
	}
	defer f.Close()
	st, _ := f.Stat()
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	http.ServeContent(w, r, "index.html", st.ModTime(), f)
}

// headerBits 把位图元数据交给前端。
func headerBits() []map[string]any {
	out := []map[string]any{
		{"bit": 0, "name": "XMailer", "label": "X-Mailer"},
		{"bit": 1, "name": "MessageId", "label": "Message-ID"},
		{"bit": 2, "name": "To", "label": "To"},
		{"bit": 3, "name": "From", "label": "From"},
		{"bit": 4, "name": "Date", "label": "Date"},
		{"bit": 5, "name": "Subject", "label": "Subject"},
		{"bit": 6, "name": "XPriority", "label": "X-Priority"},
		{"bit": 7, "name": "MimeVersion", "label": "MIME-Version"},
	}
	return out
}

// varsHelp 返回模板变量提示（按族分组，共 116 个，见 docs/FEATURE-MATRIX.md 附录）。
func varsHelp() []map[string]string {
	groups := []struct {
		family string
		names  []string
	}{
		{"发件人", []string{"sender", "sender_name", "sender_name_b64", "from_name", "from_name_b64", "sender_email", "from_email", "sender_domain", "from_domain", "sender_localpart", "sender_user"}},
		{"收件人", []string{"to_email", "to_name", "to_domain", "recipient_email", "recipient_name", "recipient_user", "recipient_localpart", "recipient_domain", "reply_to"}},
		{"信封", []string{"envelope_from", "envelope_to", "return_path", "mail_from", "rcpt_to"}},
		{"主题正文", []string{"subject", "subject_b64", "body", "text", "html", "content", "content_type", "content_transfer_encoding", "encoding", "charset", "boundary", "mime_boundary", "filename", "attachment", "attachment_name"}},
		{"协议主机", []string{"helo", "ehlo", "hostname", "fqdn", "server_hostname", "mx_domain", "mx_host", "smtp_ip", "server_ip", "remote_ip", "local_ip", "ip"}},
		{"标识", []string{"message_id", "msgid", "uuid", "guid", "random_uuid", "session_id", "request_id", "trace_id", "queue_id", "task_id", "id", "index", "sequence", "counter", "seq", "batch_id", "mail_id"}},
		{"随机", []string{"random", "random_id", "random_token", "random_hex", "random_number", "number_random", "random_text", "random_alnum", "random_upper", "random_upper_alnum", "random_lower", "random_lower_alnum", "random_username", "username", "username_random"}},
		{"人名", []string{"person_name", "random_name", "random_fullname", "first_name", "last_name"}},
		{"时间", []string{"date", "time", "datetime", "timestamp", "unix_timestamp", "rfc_date", "rfc2822_date", "mail_date", "year", "yyyy", "month", "mm", "day", "dd", "hour", "minute", "second", "ss", "weekday", "timezone"}},
		{"画像", []string{"threatscore", "threat_score", "city", "country", "company", "address", "phone"}},
	}
	var out []map[string]string
	for _, g := range groups {
		for _, n := range g.names {
			out = append(out, map[string]string{"key": n, "label": g.family})
		}
	}
	return out
}

var errNotFound = errors.New("记录不存在")
