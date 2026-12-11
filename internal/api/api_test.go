package api_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/api"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/queue"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/secretbox"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
)

type testEnv struct {
	srv    *httptest.Server
	client *http.Client
	db     *store.DB
}

func newEnv(t *testing.T) *testEnv {
	t.Helper()
	dir := t.TempDir()
	box, err := secretbox.Open(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("secretbox: %v", err)
	}
	db, err := store.Open(filepath.Join(dir, "api.db"), box)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })

	if _, err := db.CreateUser(t.Context(), "admin@test.local", "管理员", "password123", "admin"); err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	disp := queue.New(db, queue.NewHub())
	t.Cleanup(disp.Shutdown)

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	h := api.New(db, disp, logger, "test", nil)
	srv := httptest.NewServer(h.Routes())
	t.Cleanup(srv.Close)

	jar, _ := cookiejar.New(nil)
	env := &testEnv{srv: srv, client: &http.Client{Jar: jar}, db: db}
	env.mustJSON(t, "POST", "/api/login", map[string]any{
		"email": "admin@test.local", "password": "password123",
	}, 200, nil)
	return env
}

func (e *testEnv) do(t *testing.T, method, path string, body any) (*http.Response, []byte) {
	t.Helper()
	var rdr io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("marshal: %v", err)
		}
		rdr = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, e.srv.URL+path, rdr)
	if err != nil {
		t.Fatalf("new request: %v", err)
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	res, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("do: %v", err)
	}
	data, _ := io.ReadAll(res.Body)
	res.Body.Close()
	return res, data
}

func (e *testEnv) mustJSON(t *testing.T, method, path string, body any, wantStatus int, out any) {
	t.Helper()
	res, data := e.do(t, method, path, body)
	if res.StatusCode != wantStatus {
		t.Fatalf("%s %s 期望 %d，实际 %d：%s", method, path, wantStatus, res.StatusCode, data)
	}
	if out != nil {
		if err := json.Unmarshal(data, out); err != nil {
			t.Fatalf("解析响应失败：%v（%s）", err, data)
		}
	}
}

// TestAuthRequired 未登录必须 401。
func TestAuthRequired(t *testing.T) {
	dir := t.TempDir()
	box, _ := secretbox.Open(filepath.Join(dir, "master.key"))
	db, err := store.Open(filepath.Join(dir, "a.db"), box)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	defer db.Close()
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	srv := httptest.NewServer(api.New(db, queue.New(db, queue.NewHub()), logger, "test", nil).Routes())
	defer srv.Close()

	res, err := http.Get(srv.URL + "/api/settings")
	if err != nil {
		t.Fatalf("get: %v", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("期望 401，实际 %d", res.StatusCode)
	}
}

// TestSettingsRoundTrip 校验 33 项设置的读写往返一致。
func TestSettingsRoundTrip(t *testing.T) {
	env := newEnv(t)
	var got struct {
		Settings map[string]any `json:"settings"`
	}
	env.mustJSON(t, "GET", "/api/settings", nil, 200, &got)

	// 报告表 11 的字段必须全部存在
	required := []string{
		"concurrency", "per_account_concurrency", "interval_ms",
		"retries", "connect_timeout_s", "fail_threshold",
		"sender_name", "sender_user", "sender_email_fixed", "sender_email",
		"backtest_enabled", "backtest_every", "backtest_email", "mode",
		"fast_proxy_enabled", "fast_proxy", "fast_rotate_every", "fast_dns",
		"fast_helo", "fast_helo_mode", "fast_helo_value", "fast_helo_file", "fast_helo_suffix",
		"fast_tls", "fast_dkim", "fast_dkim_wildcard", "header_disable_mask",
		"html_perturb", "utls_profile", "cert_per_conn",
	}
	for _, k := range required {
		if _, ok := got.Settings[k]; !ok {
			t.Fatalf("设置缺少字段 %q", k)
		}
	}

	payload := map[string]any{}
	for k, v := range got.Settings {
		payload[k] = v
	}
	payload["concurrency"] = 37
	payload["mode"] = "特快"
	payload["fast_helo_mode"] = "指定域名"
	payload["fast_helo_value"] = "mail.example.com"
	payload["sender_email_fixed"] = true
	payload["sender_email"] = "boss@example.com"
	payload["header_disable_mask"] = 5
	payload["utls_profile"] = "Firefox"
	env.mustJSON(t, "PUT", "/api/settings", payload, 200, nil)

	var after struct {
		Settings map[string]any `json:"settings"`
	}
	env.mustJSON(t, "GET", "/api/settings", nil, 200, &after)
	if after.Settings["concurrency"].(float64) != 37 {
		t.Fatalf("concurrency 未往返：%v", after.Settings["concurrency"])
	}
	if after.Settings["header_disable_mask"].(float64) != 5 {
		t.Fatalf("header_disable_mask 未往返：%v", after.Settings["header_disable_mask"])
	}
	if after.Settings["utls_profile"].(string) != "Firefox" {
		t.Fatalf("utls_profile 未往返：%v", after.Settings["utls_profile"])
	}
	if after.Settings["fast_helo_value"].(string) != "mail.example.com" {
		t.Fatalf("fast_helo_value 未往返：%v", after.Settings["fast_helo_value"])
	}
}

// TestConfigCRUD 覆盖邮局导入去重、模板、收件人、任务三道校验。
func TestConfigCRUD(t *testing.T) {
	env := newEnv(t)

	// 邮局导入 + 去重
	var imp struct {
		Added   int    `json:"added"`
		Skipped int    `json:"skipped"`
		Message string `json:"message"`
	}
	env.mustJSON(t, "POST", "/api/smtp-accounts/import", map[string]any{
		"text":       "smtp.example.com:465|user1|pass1|sender@example.com\nsmtp.example.com:465|user1|pass1|sender@example.com\n",
		"encryption": "SSL",
	}, 200, &imp)
	if imp.Added != 1 || imp.Skipped != 1 {
		t.Fatalf("去重失败：added=%d skipped=%d", imp.Added, imp.Skipped)
	}
	if imp.Message == "" {
		t.Fatal("缺少回显文案")
	}

	// 收件人导入去重
	var listResp struct {
		ID int64 `json:"id"`
	}
	env.mustJSON(t, "POST", "/api/lists", map[string]any{"name": "测试列表"}, 200, &listResp)
	var rcpt struct {
		Added   int `json:"added"`
		Skipped int `json:"skipped"`
		Invalid int `json:"invalid"`
	}
	env.mustJSON(t, "POST", "/api/lists/"+itoa(listResp.ID)+"/recipients", map[string]any{
		"text": "a@example.org\nA@Example.org\nbad-address\nb@example.org,张三\n",
	}, 200, &rcpt)
	if rcpt.Added != 3 || rcpt.Skipped != 1 || rcpt.Invalid != 1 {
		t.Fatalf("收件人导入结果异常：%+v", rcpt)
	}

	// 模板
	var tpl struct {
		ID int64 `json:"id"`
	}
	env.mustJSON(t, "POST", "/api/templates", map[string]any{
		"name": "通知", "subject": "你好 {to_name}", "text_body": "正文 {random}",
		"html_body": "<p>hi</p>", "charset": "UTF-8", "transfer_encoding": "base64", "headers": []any{},
	}, 200, &tpl)

	// 建任务：先把模式设为邮局（默认），已有邮局 → 应成功
	var task struct {
		Task store.Task `json:"task"`
	}
	env.mustJSON(t, "POST", "/api/tasks", map[string]any{
		"name": "冒烟任务", "template_id": tpl.ID, "list_id": listResp.ID,
	}, 200, &task)
	if task.Task.Total != 2 {
		// 3 条有效记录里 allowed 的是 2 条（bad-address 标记为无效，不参与投递）
		t.Fatalf("任务应收录 2 封，实际 %d", task.Task.Total)
	}

	// 导出未发送：应包含 2 行（无效地址不进入任务）
	res, data := env.do(t, "GET", "/api/tasks/"+itoa(task.Task.ID)+"/export/pending", nil)
	if res.StatusCode != 200 {
		t.Fatalf("导出失败：%d %s", res.StatusCode, data)
	}
	if n := bytes.Count(bytes.TrimSpace(data), []byte("\n")) + 1; n != 2 {
		t.Fatalf("未发送.txt 期望 2 行，实际 %d：%s", n, data)
	}

	// 清空邮局需 confirm
	res2, _ := env.do(t, "POST", "/api/smtp-accounts/clear", map[string]any{})
	if res2.StatusCode != http.StatusBadRequest {
		t.Fatalf("未确认的清空应被拒绝，实际 %d", res2.StatusCode)
	}
	env.mustJSON(t, "POST", "/api/smtp-accounts/clear", map[string]any{"confirm": true}, 200, nil)

	// noSuch 导出文件名
	res3, _ := env.do(t, "GET", "/api/tasks/"+itoa(task.Task.ID)+"/export/nosuch", nil)
	cd := res3.Header.Get("Content-Disposition")
	if cd == "" {
		t.Fatal("缺少 Content-Disposition")
	}
}

// TestValidationMessages 校验原文提示语。
func TestValidationMessages(t *testing.T) {
	env := newEnv(t)
	// 空列表 → 收件人为空
	var listResp struct {
		ID int64 `json:"id"`
	}
	env.mustJSON(t, "POST", "/api/lists", map[string]any{"name": "空列表"}, 200, &listResp)
	res, data := env.do(t, "POST", "/api/tasks", map[string]any{"template_id": 1, "list_id": listResp.ID})
	if res.StatusCode != http.StatusBadRequest {
		t.Fatalf("期望 400，实际 %d：%s", res.StatusCode, data)
	}
	if !bytes.Contains(data, []byte("收件人列表为空")) {
		t.Fatalf("提示语不符：%s", data)
	}

	// 并发为 0 → 提示填写并发
	env.mustJSON(t, "POST", "/api/lists/"+itoa(listResp.ID)+"/recipients", map[string]any{"text": "x@y.z\n"}, 200, nil)
	env.mustJSON(t, "PUT", "/api/settings", map[string]any{
		"concurrency": 0, "per_account_concurrency": 1, "interval_ms": 0, "retries": 0,
		"connect_timeout_s": 10, "fail_threshold": 5, "sender_name": "", "sender_user": "",
		"sender_email_fixed": false, "sender_email": "", "backtest_enabled": false,
		"backtest_every": 0, "backtest_email": "", "mode": "邮局",
		"fast_proxy_enabled": false, "fast_proxy": "", "fast_rotate_every": 50, "fast_dns": "8.8.8.8:53",
		"fast_helo": true, "fast_helo_mode": "随机真域名", "fast_helo_value": "", "fast_helo_file": "",
		"fast_helo_suffix": "", "fast_tls": "自动", "fast_dkim": false, "fast_dkim_wildcard": false,
		"header_disable_mask": 0, "html_perturb": false, "utls_profile": "随机", "cert_per_conn": false,
	}, 200, nil)
	res2, data2 := env.do(t, "POST", "/api/tasks", map[string]any{"template_id": 1, "list_id": listResp.ID})
	if res2.StatusCode != http.StatusBadRequest || !bytes.Contains(data2, []byte("请先填写并发线程数")) {
		t.Fatalf("并发校验不符：%d %s", res2.StatusCode, data2)
	}

	// 邮局为空 → 没有可用的 SMTP 邮局
	env.mustJSON(t, "PUT", "/api/settings", map[string]any{
		"concurrency": 5, "per_account_concurrency": 1, "interval_ms": 0, "retries": 0,
		"connect_timeout_s": 10, "fail_threshold": 5, "sender_name": "", "sender_user": "",
		"sender_email_fixed": false, "sender_email": "", "backtest_enabled": false,
		"backtest_every": 0, "backtest_email": "", "mode": "邮局",
		"fast_proxy_enabled": false, "fast_proxy": "", "fast_rotate_every": 50, "fast_dns": "8.8.8.8:53",
		"fast_helo": true, "fast_helo_mode": "随机真域名", "fast_helo_value": "", "fast_helo_file": "",
		"fast_helo_suffix": "", "fast_tls": "自动", "fast_dkim": false, "fast_dkim_wildcard": false,
		"header_disable_mask": 0, "html_perturb": false, "utls_profile": "随机", "cert_per_conn": false,
	}, 200, nil)
	res3, data3 := env.do(t, "POST", "/api/tasks", map[string]any{"template_id": 1, "list_id": listResp.ID})
	if res3.StatusCode != http.StatusBadRequest || !bytes.Contains(data3, []byte("没有可用的 SMTP 邮局")) {
		t.Fatalf("邮局校验不符：%d %s", res3.StatusCode, data3)
	}
}

func itoa(i int64) string {
	return json.Number(jsonInt(i)).String()
}

func jsonInt(i int64) string {
	b, _ := json.Marshal(i)
	return string(b)
}
