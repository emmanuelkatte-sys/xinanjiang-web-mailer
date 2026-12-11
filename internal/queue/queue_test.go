package queue_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"io"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/queue"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/secretbox"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/testutil"
)

func newDB(t *testing.T) *store.DB {
	t.Helper()
	dir := t.TempDir()
	box, err := secretbox.Open(filepath.Join(dir, "master.key"))
	if err != nil {
		t.Fatalf("secretbox: %v", err)
	}
	db, err := store.Open(filepath.Join(dir, "test.db"), box)
	if err != nil {
		t.Fatalf("store: %v", err)
	}
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func waitDone(t *testing.T, db *store.DB, disp *queue.Dispatcher, taskID int64, timeout time.Duration) store.Task {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		task, err := db.TaskByID(context.Background(), taskID)
		if err != nil {
			t.Fatalf("TaskByID: %v", err)
		}
		if task.State == config.TaskDone || task.State == config.TaskStopped || task.State == config.TaskFailed {
			return task
		}
		time.Sleep(50 * time.Millisecond)
	}
	t.Fatalf("任务在 %s 内未结束", timeout)
	return store.Task{}
}

func setupTask(t *testing.T, db *store.DB, settings config.Settings) (userID, taskID int64) {
	t.Helper()
	ctx := context.Background()
	uid, err := db.CreateUser(ctx, "u@example.com", "测试", "password123", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.SaveSettings(ctx, uid, settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	// 收件人（第一封带姓名，用于校验 {to_name}）
	listID, err := db.SaveList(ctx, store.List{UserID: uid, Name: "默认"})
	if err != nil {
		t.Fatalf("SaveList: %v", err)
	}
	if _, err := db.ImportRecipients(ctx, listID, "a@example.org,张三\nb@example.org\n"); err != nil {
		t.Fatalf("ImportRecipients: %v", err)
	}
	// 模板
	tplID, err := db.SaveTemplate(ctx, store.Template{
		UserID: uid, Name: "默认", Subject: "测试主题 {random_number}",
		TextBody: "hello {to_email} 姓名={to_name} {random}", Charset: "UTF-8", TransferEncoding: "base64",
	})
	if err != nil {
		t.Fatalf("SaveTemplate: %v", err)
	}
	task, err := db.CreateTask(ctx, store.CreateTaskInput{
		UserID: uid, Name: "集成测试", TemplateID: tplID, ListID: listID, Settings: settings,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	return uid, task.ID
}

// TestPostOfficeEndToEnd 走邮局模式：中继到本地 mock SMTP，校验成功计数与信件内容。
func TestPostOfficeEndToEnd(t *testing.T) {
	mock, err := testutil.StartMockSMTP()
	if err != nil {
		t.Fatalf("mock: %v", err)
	}
	defer mock.Close()

	db := newDB(t)
	ctx := context.Background()
	settings := config.Default()
	settings.Mode = config.ModePostOffice
	settings.Concurrency = 2
	settings.IntervalMS = 0
	settings.Retries = 1
	settings.SenderEmailFixed = true
	settings.SenderEmail = "sender@example.com"
	settings.HeaderDisableMask = 1 << 1 // 禁用 Message-ID

	uid, taskID := setupTask(t, db, settings)

	accID, err := db.SaveAccount(ctx, store.SMTPAccount{
		UserID: uid, Name: "mock", Host: mock.Host(), Port: mock.Port(),
		Encryption: config.TLSDisabled, Username: "user@example.com", Password: "secret",
		FromEmail: "sender@example.com", Enabled: true,
	})
	if err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	_ = accID

	disp := queue.New(db, queue.NewHub())
	t.Cleanup(disp.Shutdown)
	if err := disp.Start(taskID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	task := waitDone(t, db, disp, taskID, 20*time.Second)
	if task.State != config.TaskDone {
		t.Fatalf("期望 已完成，实际 %s（%s）", task.State, task.LastError)
	}

	counters, err := db.RecomputeCounters(ctx, taskID)
	if err != nil {
		t.Fatalf("RecomputeCounters: %v", err)
	}
	if counters.OK != 2 {
		t.Fatalf("期望 2 封成功，实际 %+v", counters)
	}
	got := mock.Received()
	if len(got) != 2 {
		t.Fatalf("mock 期望收到 2 封，实际 %d", len(got))
	}
	for _, body := range got {
		if containsHeader(body, "Message-ID:") {
			t.Fatalf("头掩码未生效：Message-ID 仍存在\n%s", body)
		}
		if !containsHeader(body, "Subject: ") {
			t.Fatalf("缺少 Subject 头\n%s", body)
		}
	}
	// {to_name} 必须取到导入时的姓名
	decoded := decodeBase64Parts(got[0] + got[1])
	if !bytes.Contains([]byte(decoded), []byte("姓名=张三")) {
		t.Fatalf("模板变量 {to_name} 未渲染，解码正文：\n%s", decoded)
	}
	if bytes.Contains([]byte(decoded), []byte("{to_name}")) {
		t.Fatalf("正文残留未替换的变量：%s", decoded)
	}
	// 导出四类文件
	if _, data, err := db.ExportFile(ctx, taskID, store.ExportOK); err != nil || len(data) == 0 {
		t.Fatalf("导出成功列表失败：%v", err)
	}
	if _, data, err := db.ExportFile(ctx, taskID, store.ExportErrors); err != nil {
		t.Fatalf("导出错误日志失败：%v", err)
	} else if len(data) != 0 {
		t.Fatalf("不应有错误日志，实际：%s", data)
	}
}

// TestNoSuchUserClassification 校验 550 被分流为“不存在”而非“失败”。
func TestNoSuchUserClassification(t *testing.T) {
	mock, err := testutil.StartMockSMTP()
	if err != nil {
		t.Fatalf("mock: %v", err)
	}
	defer mock.Close()
	mock.RejectAll = true

	db := newDB(t)
	ctx := context.Background()
	settings := config.Default()
	settings.Mode = config.ModePostOffice
	settings.Concurrency = 1
	settings.IntervalMS = 0
	settings.Retries = 3
	settings.SenderEmailFixed = true
	settings.SenderEmail = "sender@example.com"

	uid, taskID := setupTask(t, db, settings)
	if _, err := db.SaveAccount(ctx, store.SMTPAccount{
		UserID: uid, Name: "mock", Host: mock.Host(), Port: mock.Port(),
		Encryption: config.TLSDisabled, Enabled: true, FromEmail: "sender@example.com",
	}); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}

	disp := queue.New(db, queue.NewHub())
	t.Cleanup(disp.Shutdown)
	if err := disp.Start(taskID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitDone(t, db, disp, taskID, 20*time.Second)

	counters, err := db.RecomputeCounters(ctx, taskID)
	if err != nil {
		t.Fatalf("RecomputeCounters: %v", err)
	}
	if counters.NoSuch != 2 {
		t.Fatalf("期望 2 封记为不存在，实际 %+v", counters)
	}
	if counters.Fail != 0 {
		t.Fatalf("550 不应计入失败，实际 %+v", counters)
	}
	if _, data, _ := db.ExportFile(ctx, taskID, store.ExportNoSuch); len(data) == 0 {
		t.Fatal("550不存在.txt 应有内容")
	}
}

// TestExpressChannelEndToEnd 走特快模式：渲染 → 本地引擎前端 → 头手术 → DKIM → 投递。
func TestExpressChannelEndToEnd(t *testing.T) {
	mock, err := testutil.StartMockSMTP()
	if err != nil {
		t.Fatalf("mock: %v", err)
	}
	defer mock.Close()

	db := newDB(t)
	ctx := context.Background()
	settings := config.Default()
	settings.Mode = config.ModeExpress
	settings.Concurrency = 1
	settings.IntervalMS = 0
	settings.Retries = 0
	settings.SenderUser = "postmaster"
	settings.SenderEmailFixed = false
	settings.FastHELOMode = config.HELORandomReal
	settings.FastTLS = config.TLSAuto
	settings.UTLSProfile = "Chrome"

	uid, taskID := setupTask(t, db, settings)
	// 自定义头：验证注入链路
	if _, err := db.SaveHeaderItem(ctx, store.HeaderItem{
		UserID: uid, Name: "X-Campaign", Value: "integration", Enabled: true,
	}); err != nil {
		t.Fatalf("SaveHeaderItem: %v", err)
	}

	disp := queue.New(db, queue.NewHub())
	disp.TestRelayAddr = mock.Addr()
	t.Cleanup(disp.Shutdown)
	if err := disp.Start(taskID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	task := waitDone(t, db, disp, taskID, 30*time.Second)
	if task.State != config.TaskDone {
		t.Fatalf("期望 已完成，实际 %s（%s）", task.State, task.LastError)
	}
	counters, err := db.RecomputeCounters(ctx, taskID)
	if err != nil {
		t.Fatalf("RecomputeCounters: %v", err)
	}
	if counters.OK != 2 {
		t.Fatalf("特快通道期望 2 封成功，实际 %+v", counters)
	}
	got := mock.Received()
	if len(got) != 2 {
		t.Fatalf("期望 2 封，实际 %d", len(got))
	}
	for _, body := range got {
		if !containsHeader(body, "X-Campaign: integration") {
			t.Fatalf("自定义头未注入\n%s", body)
		}
	}
	// 明细应记录 TLS 指纹
	logs, err := db.ListSendLogs(ctx, taskID, 10)
	if err != nil {
		t.Fatalf("ListSendLogs: %v", err)
	}
	if len(logs) == 0 {
		t.Fatal("缺少投递明细")
	}
	hasTLS := false
	for _, l := range logs {
		if l.TLSProfile != "" || l.JA3 != "" {
			hasTLS = true
		}
	}
	if !hasTLS {
		t.Fatalf("明细未记录 TLS 指纹：%+v", logs[0])
	}
}

func containsHeader(body, prefix string) bool {
	for _, line := range splitLines(body) {
		if len(line) >= len(prefix) && equalFold(line[:len(prefix)], prefix) {
			return true
		}
	}
	return false
}

// decodeBase64Parts 把消息里所有 base64 传输块解码后拼接，便于断言正文内容。
func decodeBase64Parts(msg string) string {
	var out strings.Builder
	inB64 := false
	var buf strings.Builder
	flush := func() {
		if buf.Len() == 0 {
			return
		}
		if dec, err := base64.StdEncoding.DecodeString(buf.String()); err == nil {
			out.Write(dec)
		}
		buf.Reset()
	}
	for _, line := range splitLines(msg) {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(strings.ToLower(trimmed), "content-transfer-encoding: base64"):
			flush()
			inB64 = true
			continue
		case strings.HasPrefix(trimmed, "--"):
			flush()
			inB64 = false
			continue
		}
		if !inB64 {
			continue
		}
		if trimmed == "" {
			continue
		}
		if strings.Contains(trimmed, ":") {
			continue
		}
		buf.WriteString(trimmed)
	}
	flush()
	return out.String()
}

func splitLines(s string) []string {
	var out []string
	cur := ""
	for _, r := range s {
		if r == '\n' {
			out = append(out, cur)
			cur = ""
			continue
		}
		if r != '\r' {
			cur += string(r)
		}
	}
	if cur != "" {
		out = append(out, cur)
	}
	return out
}

func equalFold(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := 0; i < len(a); i++ {
		ca, cb := a[i], b[i]
		if ca >= 'A' && ca <= 'Z' {
			ca += 'a' - 'A'
		}
		if cb >= 'A' && cb <= 'Z' {
			cb += 'a' - 'A'
		}
		if ca != cb {
			return false
		}
	}
	return true
}

var _ = io.Discard
var _ = slog.Default

// TestRecipientVarsAndHTMLBody 覆盖原版两项语义：
//  1. 收件人级自定义变量（收件人.变量 Dictionary）参与模板替换；
//  2. 模板「正文 + HTML正文(bool)」——勾选后正文按 HTML 发送。
func TestRecipientVarsAndHTMLBody(t *testing.T) {
	mock, err := testutil.StartMockSMTP()
	if err != nil {
		t.Fatalf("mock: %v", err)
	}
	defer mock.Close()

	db := newDB(t)
	ctx := context.Background()
	settings := config.Default()
	settings.Mode = config.ModePostOffice
	settings.Concurrency = 1
	settings.IntervalMS = 0
	settings.Retries = 0
	settings.SenderEmailFixed = true
	settings.SenderEmail = "sender@example.com"

	uid, err := db.CreateUser(ctx, "v@example.com", "变量", "password123", "admin")
	if err != nil {
		t.Fatalf("CreateUser: %v", err)
	}
	if err := db.SaveSettings(ctx, uid, settings); err != nil {
		t.Fatalf("SaveSettings: %v", err)
	}
	listID, err := db.SaveList(ctx, store.List{UserID: uid, Name: "变量名单"})
	if err != nil {
		t.Fatalf("SaveList: %v", err)
	}
	if _, err := db.ImportRecipients(ctx, listID, "v@example.org,变量人,city=Osaka;order=42\n"); err != nil {
		t.Fatalf("ImportRecipients: %v", err)
	}
	// 校验变量已入库
	entries, err := db.PendingRecipients(ctx, listID)
	if err != nil || len(entries) != 1 {
		t.Fatalf("PendingRecipients: %v %d", err, len(entries))
	}
	if entries[0].Vars["city"] != "Osaka" || entries[0].Vars["order"] != "42" {
		t.Fatalf("收件人变量未保存：%+v", entries[0].Vars)
	}

	tplID, err := db.SaveTemplate(ctx, store.Template{
		UserID: uid, Name: "HTML正文", Subject: "订单 {order}",
		TextBody: "<b>{order}-{city}-{recipient_name}</b>", HTMLAsBody: true,
		Charset: "UTF-8", TransferEncoding: "base64",
	})
	if err != nil {
		t.Fatalf("SaveTemplate: %v", err)
	}
	if _, err := db.SaveAccount(ctx, store.SMTPAccount{
		UserID: uid, Name: "mock", Host: mock.Host(), Port: mock.Port(),
		Encryption: config.TLSDisabled, Enabled: true, FromEmail: "sender@example.com",
	}); err != nil {
		t.Fatalf("SaveAccount: %v", err)
	}
	task, err := db.CreateTask(ctx, store.CreateTaskInput{
		UserID: uid, Name: "变量测试", TemplateID: tplID, ListID: listID, Settings: settings,
	})
	if err != nil {
		t.Fatalf("CreateTask: %v", err)
	}
	disp := queue.New(db, queue.NewHub())
	t.Cleanup(disp.Shutdown)
	if err := disp.Start(task.ID); err != nil {
		t.Fatalf("Start: %v", err)
	}
	waitDone(t, db, disp, task.ID, 20*time.Second)

	counters, _ := db.RecomputeCounters(ctx, task.ID)
	if counters.OK != 1 {
		t.Fatalf("期望 1 封成功，实际 %+v", counters)
	}
	got := mock.Received()
	if len(got) != 1 {
		t.Fatalf("期望 1 封，实际 %d", len(got))
	}
	body := got[0]
	if !bytes.Contains([]byte(body), []byte("Content-Type: text/html")) {
		t.Fatalf("正文应按 HTML 发送，实际：\n%s", body)
	}
	decoded := decodeBase64Parts(body)
	for _, want := range []string{"42", "Osaka", "变量人"} {
		if !bytes.Contains([]byte(decoded), []byte(want)) {
			t.Fatalf("变量 %q 未替换，解码正文：%s", want, decoded)
		}
	}
}

// TestChannelReuseAndPerConnLimit 对齐原版通道池语义：
// 未设每连接上限时多封复用同一条连接；设了上限则按上限重连。
func TestChannelReuseAndPerConnLimit(t *testing.T) {
	run := func(perConn int, wantConns int, name string) {
		t.Helper()
		mock, err := testutil.StartMockSMTP()
		if err != nil {
			t.Fatalf("mock: %v", err)
		}
		defer mock.Close()

		db := newDB(t)
		ctx := context.Background()
		settings := config.Default()
		settings.Mode = config.ModePostOffice
		settings.Concurrency = 1
		settings.IntervalMS = 0
		settings.Retries = 0
		settings.SenderEmailFixed = true
		settings.SenderEmail = "sender@example.com"

		uid, taskID := setupTask(t, db, settings)
		if _, err := db.SaveAccount(ctx, store.SMTPAccount{
			UserID: uid, Name: name, Host: mock.Host(), Port: mock.Port(),
			Encryption: config.TLSDisabled, Enabled: true, FromEmail: "sender@example.com",
			PerConnLimit: perConn,
		}); err != nil {
			t.Fatalf("SaveAccount: %v", err)
		}

		disp := queue.New(db, queue.NewHub())
		t.Cleanup(disp.Shutdown)
		if err := disp.Start(taskID); err != nil {
			t.Fatalf("Start: %v", err)
		}
		waitDone(t, db, disp, taskID, 20*time.Second)

		counters, _ := db.RecomputeCounters(ctx, taskID)
		if counters.OK != 2 {
			t.Fatalf("%s：期望 2 封成功，实际 %+v", name, counters)
		}
		if got := mock.Conns(); got != wantConns {
			t.Fatalf("%s：期望建 %d 条连接，实际 %d", name, wantConns, got)
		}
	}

	// 不限每连接上限 → 2 封复用 1 条连接
	run(0, 1, "reuse")
	// 每连接 1 封 → 2 封需 2 条连接
	run(1, 2, "perconn1")
}
