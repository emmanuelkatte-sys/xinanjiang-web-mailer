package api

import (
	"context"
	"fmt"
	"io"
	"mime"
	"net/http"
	"net/url"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"

	charsetpkg "github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/charset"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/probe"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
)

func guessMIME(name string) string {
	if ct := mime.TypeByExtension(filepath.Ext(name)); ct != "" {
		if i := strings.IndexByte(ct, ';'); i > 0 {
			return ct[:i]
		}
		return ct
	}
	return "application/octet-stream"
}

// ── 收件人列表 ──

func (s *Server) handleListLists(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListLists(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"lists": items})
}

func (s *Server) handleSaveList(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Name   string `json:"name"`
		Source string `json:"source"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	id, err := s.DB.SaveList(r.Context(), store.List{UserID: u.ID, Name: req.Name, Source: req.Source})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"id": id})
}

func (s *Server) handleDeleteList(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err := s.DB.DeleteList(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleImportRecipients(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	listID, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	lists, err := s.DB.ListLists(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	found := false
	for _, l := range lists {
		if l.ID == listID {
			found = true
			break
		}
	}
	if !found {
		writeErr(w, http.StatusNotFound, "列表不存在")
		return
	}
	var req struct {
		Text string `json:"text"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	res, err := s.DB.ImportRecipients(r.Context(), listID, req.Text)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "recipients.import", strconv.FormatInt(listID, 10),
		fmt.Sprintf("added=%d skipped=%d invalid=%d", res.Added, res.Skipped, res.Invalid))
	writeJSON(w, http.StatusOK, res)
}

// handleUploadRecipients 从上传的文本文件导入收件人，自动探测编码
// （对齐原版 文件服务.探测编码：BOM → UTF-8 → GBK 回退）。
func (s *Server) handleUploadRecipients(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	listID, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	lists, err := s.DB.ListLists(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	found := false
	for _, l := range lists {
		if l.ID == listID {
			found = true
			break
		}
	}
	if !found {
		writeErr(w, http.StatusNotFound, "列表不存在")
		return
	}
	if err := r.ParseMultipartForm(16 << 20); err != nil {
		writeErr(w, http.StatusBadRequest, "解析上传失败："+err.Error())
		return
	}
	file, hdr, err := r.FormFile("file")
	if err != nil {
		writeErr(w, http.StatusBadRequest, "缺少 file 字段")
		return
	}
	defer file.Close()
	raw, err := io.ReadAll(io.LimitReader(file, 16<<20))
	if err != nil {
		writeErr(w, http.StatusBadRequest, "读取文件失败")
		return
	}
	text, detected, derr := charsetpkg.DecodeAuto(raw)
	if derr != nil {
		writeErr(w, http.StatusBadRequest, "文件编码无法识别："+derr.Error())
		return
	}
	res, err := s.DB.ImportRecipients(r.Context(), listID, text)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	s.audit(r, "recipients.upload", strconv.FormatInt(listID, 10),
		fmt.Sprintf("%s encoding=%s added=%d skipped=%d", hdr.Filename, detected, res.Added, res.Skipped))
	writeJSON(w, http.StatusOK, map[string]any{
		"added": res.Added, "skipped": res.Skipped, "invalid": res.Invalid,
		"encoding": detected, "file_name": hdr.Filename,
		"message": fmt.Sprintf("导入完成（%s 编码）：新增 %d 个，跳过重复 %d 个",
			detected, res.Added, res.Skipped),
	})
}

func (s *Server) handleListRecipients(w http.ResponseWriter, r *http.Request) {
	listID, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	offset, _ := strconv.Atoi(r.URL.Query().Get("offset"))
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	items, total, err := s.DB.ListRecipients(r.Context(), listID, offset, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"recipients": items, "total": total})
}

func (s *Server) handleResetList(w http.ResponseWriter, r *http.Request) {
	listID, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if err := s.DB.ResetListStatus(r.Context(), listID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// ── 任务 ──

func (s *Server) handleListTasks(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	items, err := s.DB.ListTasks(r.Context(), u.ID, 100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"tasks": items})
}

type createTaskRequest struct {
	Name       string `json:"name"`
	TemplateID int64  `json:"template_id"`
	ListID     int64  `json:"list_id"`
	Mode       string `json:"mode"`
}

func (s *Server) handleCreateTask(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req createTaskRequest
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	settings, err := s.DB.GetSettings(r.Context(), u.ID)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	if req.Mode != "" {
		settings.Mode = req.Mode
	}

	// 三道校验（原文顺序）
	if n, _ := s.DB.ListCount(r.Context(), req.ListID); n == 0 {
		writeErr(w, http.StatusBadRequest, "收件人列表为空，请先导入收件人")
		return
	}
	if settings.Concurrency <= 0 {
		writeErr(w, http.StatusBadRequest, "请先填写并发线程数")
		return
	}
	if settings.Mode == config.ModePostOffice {
		accounts, aerr := s.DB.EnabledAccounts(r.Context(), u.ID)
		if aerr != nil {
			writeErr(w, http.StatusInternalServerError, aerr.Error())
			return
		}
		if len(accounts) == 0 {
			writeErr(w, http.StatusBadRequest, "没有可用的 SMTP 邮局，请先导入并启用")
			return
		}
	}
	if req.TemplateID == 0 {
		writeErr(w, http.StatusBadRequest, "未选择模板")
		return
	}
	if verr := settings.Validate(); verr != nil {
		writeErr(w, http.StatusBadRequest, verr.Error())
		return
	}

	task, err := s.DB.CreateTask(r.Context(), store.CreateTaskInput{
		UserID: u.ID, Name: req.Name, Mode: settings.Mode,
		TemplateID: req.TemplateID, ListID: req.ListID, Settings: settings,
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "task.create", fmt.Sprintf("task=%d", task.ID), fmt.Sprintf("total=%d mode=%s", task.Total, task.Mode))
	writeJSON(w, http.StatusOK, map[string]any{"task": task})
}

func (s *Server) handleGetTask(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	sum, err := s.DB.Summary(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	writeJSON(w, http.StatusOK, sum)
}

func (s *Server) handleTaskStart(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	task, err := s.DB.GetTask(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	if err := s.Queue.Start(task.ID); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, "task.start", fmt.Sprintf("task=%d", id), "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTaskPause(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := s.DB.GetTask(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	if err := s.Queue.Pause(id); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, "task.pause", fmt.Sprintf("task=%d", id), "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTaskResume(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := s.DB.GetTask(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	if err := s.Queue.Resume(id); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, "task.resume", fmt.Sprintf("task=%d", id), "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

func (s *Server) handleTaskStop(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := s.DB.GetTask(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	if err := s.Queue.Stop(id); err != nil {
		writeErr(w, http.StatusConflict, err.Error())
		return
	}
	s.audit(r, "task.stop", fmt.Sprintf("task=%d", id), "")
	writeJSON(w, http.StatusOK, map[string]any{"ok": true})
}

// handleTaskReset 把非终态项复位，便于重跑。
func (s *Server) handleTaskReset(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	task, err := s.DB.GetTask(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	if s.Queue.Running(task.ID) {
		writeErr(w, http.StatusConflict, "任务正在运行，请先停止")
		return
	}
	if err := s.DB.ResetTaskItems(r.Context(), task.ID); err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	_ = s.DB.SetTaskState(r.Context(), task.ID, config.TaskIdle)
	c, _ := s.DB.RecomputeCounters(r.Context(), task.ID)
	_ = s.DB.UpdateTaskCounters(r.Context(), task.ID, c)
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "counters": c})
}

// handleTaskEvents 是 SSE 进度流。
func (s *Server) handleTaskEvents(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := s.DB.GetTask(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	flusher, ok := w.(http.Flusher)
	if !ok {
		writeErr(w, http.StatusInternalServerError, "当前服务不支持流式推送")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("Connection", "keep-alive")
	w.Header().Set("X-Accel-Buffering", "no")
	w.WriteHeader(http.StatusOK)

	ch, cancel := s.Queue.Hub().Subscribe(id)
	defer cancel()

	// 首帧：当前快照
	if sum, err := s.DB.Summary(r.Context(), u.ID, id); err == nil {
		fmt.Fprintf(w, "event: snapshot\ndata: %s\n\n", mustJSON(sum))
		flusher.Flush()
	}
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-r.Context().Done():
			return
		case msg, ok := <-ch:
			if !ok {
				return
			}
			fmt.Fprintf(w, "event: progress\ndata: %s\n\n", msg)
			flusher.Flush()
		case <-ticker.C:
			fmt.Fprint(w, ": ping\n\n")
			flusher.Flush()
		}
	}
}

func (s *Server) handleTaskLogs(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := s.DB.GetTask(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	limit, _ := strconv.Atoi(r.URL.Query().Get("limit"))
	logs, err := s.DB.ListSendLogs(r.Context(), id, limit)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": logs})
}

// handleTaskExport 输出四类分流文件。
func (s *Server) handleTaskExport(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := s.DB.GetTask(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusNotFound, "任务不存在")
		return
	}
	kind := store.ExportKind(chi.URLParam(r, "kind"))
	name, data, err := s.DB.ExportFile(r.Context(), id, kind)
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	s.audit(r, "task.export", fmt.Sprintf("task=%d", id), string(kind))
	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s", url.PathEscape(name), url.PathEscape(name)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(data)
}

// ── 探测 ──

func (s *Server) handleListProbes(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	runs, err := s.DB.ListProbeRuns(r.Context(), u.ID, 100)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"runs": runs})
}

func (s *Server) handleCreateProbe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	var req struct {
		Kind  string `json:"kind"`
		Input string `json:"input"`
	}
	if err := readJSON(r, &req); err != nil {
		writeErr(w, http.StatusBadRequest, "请求格式错误")
		return
	}
	opt := probe.Options{Profile: "随机", Timeout: 20 * time.Second}
	settings, _ := s.DB.GetSettings(r.Context(), u.ID)
	opt.DNS = settings.FastDNS
	if settings.FastProxyEnabled {
		opt.Proxy = settings.FastProxy
	}

	var hosts []string
	switch req.Kind {
	case "caps":
		hosts = []string{strings.TrimSpace(req.Input)}
	case "jpcheck":
		hosts = probe.JPRealDomains()
	case "hostsfile", "quantumtest":
		for _, line := range strings.Split(req.Input, "\n") {
			if l := strings.TrimSpace(line); l != "" && !strings.HasPrefix(l, "#") {
				hosts = append(hosts, l)
			}
		}
	default:
		writeErr(w, http.StatusBadRequest, "未知探测类型")
		return
	}
	if len(hosts) == 0 {
		writeErr(w, http.StatusBadRequest, "探测目标为空")
		return
	}
	runID, err := s.DB.CreateProbeRun(r.Context(), u.ID, req.Kind, req.Input, len(hosts))
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}

	// 异步执行，前端轮询 /api/probes/{id}。
	// 注意：探测生命周期独立于本次请求，必须用独立 context。
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Minute)
		defer cancel()
		var items []probe.Item
		switch req.Kind {
		case "caps":
			items = []probe.Item{probe.Caps(ctx, hosts[0], opt)}
		case "jpcheck":
			items = probe.JPCheck(ctx, opt)
		case "hostsfile":
			items = probe.RunBatch(ctx, hosts, 32, func(c context.Context, h string) probe.Item {
				return probe.StartTLS(c, h, opt)
			})
		case "quantumtest":
			items = probe.RunBatch(ctx, hosts, 32, func(c context.Context, h string) probe.Item {
				return probe.QuantumTest(c, h, opt)
			})
		}
		state := "已完成"
		if err := s.DB.AddProbeResults(context.Background(), runID, items); err != nil {
			state = "失败"
		}
		_ = s.DB.FinishProbeRun(context.Background(), runID, state)
	}()

	s.audit(r, "probe.create", req.Kind, fmt.Sprintf("run=%d targets=%d", runID, len(hosts)))
	writeJSON(w, http.StatusOK, map[string]any{"id": runID, "total": len(hosts)})
}

func (s *Server) handleGetProbe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	run, err := s.DB.GetProbeRun(r.Context(), u.ID, id)
	if err != nil {
		writeErr(w, http.StatusNotFound, "探测不存在")
		return
	}
	items, err := s.DB.ListProbeResults(r.Context(), id, 1000)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"run": run, "results": items})
}

func (s *Server) handleExportProbe(w http.ResponseWriter, r *http.Request) {
	u := currentUser(r)
	id, _ := strconv.ParseInt(chi.URLParam(r, "id"), 10, 64)
	if _, err := s.DB.GetProbeRun(r.Context(), u.ID, id); err != nil {
		writeErr(w, http.StatusNotFound, "探测不存在")
		return
	}
	csv, err := s.DB.ExportProbeCSV(r.Context(), id)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	name := fmt.Sprintf("probe-%d.csv", id)
	w.Header().Set("Content-Type", "text/csv; charset=utf-8")
	w.Header().Set("Content-Disposition",
		fmt.Sprintf("attachment; filename=\"%s\"; filename*=UTF-8''%s", name, url.PathEscape(name)))
	_, _ = w.Write([]byte("\ufeff" + csv))
}

// ── 审计 ──

func (s *Server) handleListAudit(w http.ResponseWriter, r *http.Request) {
	items, err := s.DB.ListAudit(r.Context(), 300)
	if err != nil {
		writeErr(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"logs": items})
}
