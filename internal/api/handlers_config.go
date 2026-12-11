package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/dkim"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/tplcheck"
)

// ── 设置 ──

func (s *Server) handleGetSettings(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	st, err := s.DB.GetSettings(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"settings": st, "ch_names": chNames()})
}

func (s *Server) handlePutSettings(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var st config.Settings
	if err := readJSON(r, &st); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误："+err.Error())
		return
	}
	if err := s.DB.SaveSettings(r.Context(), u.ID, st); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "settings.save", "settings", config.FormatHeaderMask(st.HeaderDisableMask))
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "message": "设置已保存"})
}

func chNames() map[string]string {
	keys := []string{
		"concurrency", "per_account_concurrency", "interval_ms", "retries", "connect_timeout_s", "fail_threshold",
		"sender_name", "sender_user", "sender_email_fixed", "sender_email",
		"backtest_enabled", "backtest_every", "backtest_email", "mode",
		"fast_proxy_enabled", "fast_proxy", "fast_rotate_every", "fast_dns",
		"fast_helo", "fast_helo_mode", "fast_helo_value", "fast_helo_file", "fast_helo_suffix",
		"fast_tls", "fast_dkim", "fast_dkim_wildcard", "header_disable_mask",
		"html_perturb", "utls_profile", "cert_per_conn",
	}
	out := map[string]string{}
	for _, k := range keys {
		out[k] = config.CHName(k)
	}
	return out
}

// ── 邮局 ──

func (s *Server) handleListAccounts(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListAccounts(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"accounts": items})
}

type accountRequest struct {
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Encryption   string `json:"encryption"`
	Username     string `json:"username"`
	Password     string `json:"password"`
	FromEmail    string `json:"from_email"`
	FromName     string `json:"from_name"`
	PerConnLimit int    `json:"per_conn_limit"`
	SendLimit    int    `json:"send_limit"`
	Enabled      bool   `json:"enabled"`
}

func (s *Server) handleSaveAccount(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req accountRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	id := int64(0)
	if v := chi.URLParam(r, "id"); v != "" {
		id, _ = strconv.ParseInt(v, 10, 64)
	}
	acc := store.SMTPAccount{
		ID: id, UserID: u.ID, Name: req.Name, Host: req.Host, Port: req.Port,
		Encryption: req.Encryption, Username: req.Username, Password: req.Password,
		FromEmail: req.FromEmail, FromName: req.FromName,
		PerConnLimit: req.PerConnLimit, SendLimit: req.SendLimit, Enabled: req.Enabled,
	}
	newID, err := s.DB.SaveAccount(r.Context(), acc)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "smtp.save", req.Host+"|"+req.Username, "")
	writeJSON(w, http.StatusOK, map[string]any{"id": newID})
}

func (s *Server) handleImportAccounts(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Text       string `json:"text"`
		Encryption string `json:"encryption"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	added, skipped, err := s.DB.ImportAccounts(r.Context(), u.ID, req.Text, req.Encryption)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "smtp.import", "smtp", fmt.Sprintf("added=%d skipped=%d", added, skipped))
	writeJSON(w, http.StatusOK, map[string]any{
		"added":   added,
		"skipped": skipped,
		"message": fmt.Sprintf("导入完成：新增 %d 个，跳过重复 %d 个", added, skipped),
	})
}

type idsRequest struct {
	IDs []int64 `json:"ids"`
}

func (s *Server) handleToggleAccounts(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		IDs     []int64 `json:"ids"`
		Enabled bool    `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := s.DB.SetAccountEnabled(r.Context(), u.ID, req.IDs, req.Enabled); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteAccounts(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		IDs     []int64 `json:"ids"`
		Confirm bool    `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if !req.Confirm {
		writeErr(w, http.StatusBadRequest, fmt.Sprintf("要删除勾选的这 %d 个邮局吗？请传 confirm=true", len(req.IDs)))
		return
	}
	n, err := s.DB.DeleteAccounts(r.Context(), u.ID, req.IDs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "smtp.delete", "smtp", fmt.Sprintf("count=%d", n))
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

func (s *Server) handleClearAccounts(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Confirm bool `json:"confirm"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if !req.Confirm {
		writeErr(w, http.StatusBadRequest, "将清空全部邮局，清空后需要重新导入。要继续吗？请传 confirm=true")
		return
	}
	n, err := s.DB.ClearAccounts(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "smtp.clear", "smtp", fmt.Sprintf("count=%d", n))
	writeJSON(w, http.StatusOK, map[string]any{"cleared": n})
}

func (s *Server) handleResetAccounts(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req idsRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := s.DB.ResetAccountCounters(r.Context(), u.ID, req.IDs); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleTestAccount 对已保存的邮局做"只验连接、不投递"的自检。
//
// 依次执行：TCP → 问候 → EHLO → STARTTLS/SSL → AUTH（有密码才做）→ QUIT。
// 不发送 MAIL/RCPT/DATA，因此不会产生任何投递。
func (s *Server) handleTestAccount(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	acc, err := s.DB.AccountByID(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "邮局不存在")
		return
	}
	settings, _ := s.DB.GetSettings(r.Context(), u.ID)
	secret, _ := s.DB.AccountSecret(r.Context(), acc.ID)

	probe := deliver.RelayProbe{
		HostPort: acc.Addr(),
		TLSMode:  acc.Encryption,
		Profile:  settings.UTLSProfile,
		Timeout:  time.Duration(settings.ConnectTimeout) * time.Second,
	}
	if strings.TrimSpace(acc.Username) != "" && secret != "" {
		probe.Auth = &deliver.Auth{Username: acc.Username, Password: secret}
	}
	res := deliver.ProbeRelay(r.Context(), probe)
	s.audit(r, "smtp.test", acc.Addr(), fmt.Sprintf("ok=%v steps=%d", res.OK, len(res.Steps)))
	writeJSON(w, http.StatusOK, res)
}

// handleRelayProbe 用临时参数试连（不落库），方便在保存前确认中继是否可用。
func (s *Server) handleRelayProbe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Host       string `json:"host"`
		Port       int    `json:"port"`
		Encryption string `json:"encryption"`
		Username   string `json:"username"`
		Password   string `json:"password"`
		Profile    string `json:"profile"`
		Proxy      string `json:"proxy"`
		TimeoutS   int    `json:"timeout_s"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if req.Port <= 0 {
		req.Port = 587
	}
	if req.Profile == "" {
		if st, err := s.DB.GetSettings(r.Context(), u.ID); err == nil {
			req.Profile = st.UTLSProfile
		}
	}
	if req.TimeoutS <= 0 {
		req.TimeoutS = 20
	}
	probe := deliver.RelayProbe{
		HostPort: net.JoinHostPort(strings.TrimSpace(req.Host), strconv.Itoa(req.Port)),
		TLSMode:  req.Encryption,
		Profile:  req.Profile,
		Proxy:    req.Proxy,
		Timeout:  time.Duration(req.TimeoutS) * time.Second,
	}
	if req.Username != "" && req.Password != "" {
		probe.Auth = &deliver.Auth{Username: req.Username, Password: req.Password}
	}
	res := deliver.ProbeRelay(r.Context(), probe)
	s.audit(r, "relay.probe", probe.HostPort, fmt.Sprintf("ok=%v", res.OK))
	writeJSON(w, http.StatusOK, res)
}

// ── 代理池 ──

func (s *Server) handleListProxies(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListProxies(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"proxies": items})
}

func (s *Server) handleImportProxies(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Text string `json:"text"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	added, skipped, err := s.DB.ImportProxies(r.Context(), u.ID, req.Text)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"added": added, "skipped": skipped,
		"message": fmt.Sprintf("导入完成：新增 %d 个，跳过 %d 个", added, skipped),
	})
}

func (s *Server) handleToggleProxies(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		IDs     []int64 `json:"ids"`
		Enabled bool    `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if err := s.DB.SetProxyEnabled(r.Context(), u.ID, req.IDs, req.Enabled); err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleDeleteProxies(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req idsRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	n, err := s.DB.DeleteProxies(r.Context(), u.ID, req.IDs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

// ── HELO 域名池 ──

func (s *Server) handleListHELODomains(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListHELODomains(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"domains": items})
}

func (s *Server) handleImportHELODomains(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Text   string `json:"text"`
		IsReal bool   `json:"is_real"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	added, skipped, err := s.DB.ImportHELODomains(r.Context(), u.ID, req.Text, req.IsReal)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"added": added, "skipped": skipped})
}

func (s *Server) handleDeleteHELODomains(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req idsRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	n, err := s.DB.DeleteHELODomains(r.Context(), u.ID, req.IDs)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"deleted": n})
}

// ── DKIM ──

func (s *Server) handleListDKIM(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListDKIMKeys(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"keys": items})
}

func (s *Server) handleSaveDKIM(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Domain     string `json:"domain"`
		Selector   string `json:"selector"`
		IsWildcard bool   `json:"is_wildcard"`
		PrivateKey string `json:"private_key"`
		Active     bool   `json:"active"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	if strings.TrimSpace(req.Selector) == "" {
		req.Selector = "mail"
	}
	pub, err := dkim.PublicDNSFor(req.PrivateKey)
	if err != nil {
		writeErr(w, http.StatusBadRequest, "私钥解析失败："+err.Error())
		return
	}
	id, err := s.DB.SaveDKIMKey(r.Context(), store.DKIMKey{
		UserID: u.ID, Domain: req.Domain, Selector: req.Selector,
		IsWildcard: req.IsWildcard, PrivateKey: req.PrivateKey, PublicDNS: pub, Active: req.Active,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "dkim.save", req.Domain+"|"+req.Selector, "")
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "public_dns": pub})
}

func (s *Server) handleDeleteDKIM(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err := s.DB.DeleteDKIMKey(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── 邮件头 ──

func (s *Server) handleListHeaders(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListHeaderItems(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"headers": items})
}

func (s *Server) handleSaveHeader(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Name    string `json:"name"`
		Value   string `json:"value"`
		Enabled bool   `json:"enabled"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	id := int64(0)
	if v := chi.URLParam(r, "id"); v != "" {
		id, _ = strconv.ParseInt(v, 10, 64)
	}
	newID, err := s.DB.SaveHeaderItem(r.Context(), store.HeaderItem{
		ID: id, UserID: u.ID, Name: req.Name, Value: req.Value, Enabled: req.Enabled,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": newID})
}

func (s *Server) handleDeleteHeader(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err := s.DB.DeleteHeaderItem(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── 模板 ──

func (s *Server) handleListTemplates(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListTemplates(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"templates": items})
}

func (s *Server) handleGetTemplate(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	t, err := s.DB.GetTemplate(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "模板不存在")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"template": t})
}

type templateRequest struct {
	Name             string              `json:"name"`
	Subject          string              `json:"subject"`
	TextBody         string              `json:"text_body"`
	HTMLBody         string              `json:"html_body"`
	HTMLAsBody       bool                `json:"html_as_body"` // 原版「正文 + HTML正文(bool)」
	Charset          string              `json:"charset"`
	TransferEncoding string              `json:"transfer_encoding"`
	Headers          []map[string]string `json:"headers"`
}

func (s *Server) handleSaveTemplate(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req templateRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	hs, _ := json.Marshal(req.Headers)
	id := int64(0)
	if v := chi.URLParam(r, "id"); v != "" {
		id, _ = strconv.ParseInt(v, 10, 64)
	}
	// 名称留空时自动命名（前端也会补，双保险）
	if strings.TrimSpace(req.Name) == "" {
		req.Name = "未命名模板 " + time.Now().Format("15:04:05")
	}
	tpl := store.Template{
		ID: id, UserID: u.ID, Name: req.Name, Subject: req.Subject,
		TextBody: req.TextBody, HTMLBody: req.HTMLBody, HTMLAsBody: req.HTMLAsBody,
		Charset: req.Charset, TransferEncoding: req.TransferEncoding, HeadersJSON: string(hs),
	}
	// 保存只拦硬错误；主题/正文为空留到开始任务时校验
	if msg := tplcheck.ValidateForSave(tpl); msg != "" {
		writeErr(w, http.StatusBadRequest, msg)
		return
	}
	newID, err := s.DB.SaveTemplate(r.Context(), tpl)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "template.save", req.Name, "")
	writeJSON(w, http.StatusOK, map[string]any{"id": newID, "message": "模板已保存"})
}

func (s *Server) handleDeleteTemplate(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err := s.DB.DeleteTemplate(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleUploadAttachment(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	tplID, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := s.DB.GetTemplate(r.Context(), u.ID, tplID); err != nil {
		writeErr(w, http.StatusNotFound, "模板不存在")
		return
	}
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "解析上传失败："+err.Error())
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少 file 字段")
		return
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 25<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "读取文件失败")
		return
	}
	mime := hdr.Header.Get("Content-Type")
	if mime == "" || mime == "application/octet-stream" {
		mime = guessMIME(hdr.Filename)
	}
	id, err := s.DB.AddAttachment(r.Context(), tplID, hdr.Filename, mime, data)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id, "file_name": hdr.Filename, "size": len(data)})
}

func (s *Server) handleDeleteAttachment(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	tplID, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	aid, _ := strconv.ParseInt(chi.URLParam(r, "aid"), 10, 64)
	if _, err := s.DB.GetTemplate(r.Context(), u.ID, tplID); err != nil {
		writeErr(w, http.StatusNotFound, "模板不存在")
		return
	}
	if err := s.DB.DeleteAttachment(r.Context(), tplID, aid); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}
