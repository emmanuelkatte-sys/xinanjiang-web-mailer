// Package api 提供 HTTP 接口、鉴权、SSE 进度与静态前端。
package api

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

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

// handleMeta 返回枚举与静态常量，供前端渲染表单。
func (s *Server) handleMeta(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, 200, map[string]any{
		"version":        s.Version,
		"modes":          []string{"邮局", "特快"},
		"helo_modes":     []string{"指定域名", "随机真域名", "随机文字域名", "文件域名"},
		"tls_modes":      []string{"无", "SSL", "StartTLS", "自动"},
		"encryptions":    []string{"无", "SSL", "StartTLS", "自动"},
		"utls_profiles":  []string{"随机", "Chrome", "Firefox", "Safari", "Edge", "iOS", "Android_11_OkHttp", "Chrome_PQ", "Go"},
		"states":         []string{"待发", "发送中", "成功", "失败", "不存在"},
		"task_states":    []string{"空闲", "运行中", "已暂停", "已停止", "已完成", "失败"},
		"probe_kinds":    []string{"caps", "jpcheck", "hostsfile", "quantumtest"},
		"export_kinds":   []string{"ok", "fail", "nosuch", "pending", "errors"},
		"header_bits":    headerBits(),
		"vars_help":      varsHelp(),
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

// varsHelp 返回模板变量提示（与报告表 14 对齐）。
func varsHelp() []map[string]string {
	pairs := [][2]string{
		{"sender", "发件邮箱"}, {"sender_name", "发件名称"}, {"sender_name_b64", "发件名称Base64"},
		{"from_name", "发件名称"}, {"from_name_b64", "发件名称Base64"}, {"sender_email", "发件邮箱"},
		{"from_email", "发件邮箱"}, {"sender_domain", "发件域"}, {"from_domain", "发件域"},
		{"sender_localpart", "发件本地部分"}, {"sender_user", "发件用户名"}, {"random_username", "随机用户名"},
		{"to_email", "收件邮箱"}, {"to_name", "收件人名"}, {"to_domain", "收件域"}, {"reply_to", "回复地址"},
		{"subject", "主题"}, {"subject_b64", "主题Base64"}, {"date", "当前日期"}, {"timestamp", "时间戳"},
		{"helo", "HELO 域名"}, {"ehlo", "EHLO 域名"}, {"mx_domain", "MX 域"}, {"mx_host", "MX 主机"}, {"smtp_ip", "SMTP IP"},
		{"random", "随机字符"}, {"random_id", "随机ID"}, {"random_uuid", "UUID"}, {"random_token", "随机令牌"},
		{"random_hex", "随机hex"}, {"random_number", "随机数字"}, {"random_text", "随机文字"},
		{"random_alnum", "随机字母数字"}, {"random_upper", "随机大写"}, {"random_upper_alnum", "随机大写字母数字"},
		{"random_lower", "随机小写"}, {"random_lower_alnum", "随机小写字母数字"},
		{"attachment", "附件"}, {"attachment_name", "附件名"},
	}
	out := make([]map[string]string, 0, len(pairs))
	for _, p := range pairs {
		out = append(out, map[string]string{"key": p[0], "label": p[1]})
	}
	return out
}

var errNotFound = errors.New("记录不存在")
