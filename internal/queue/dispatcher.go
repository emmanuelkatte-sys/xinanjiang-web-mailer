package queue

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/engine"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/tplcheck"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/vars"
)

// Dispatcher 管理每个任务的运行实例。
type Dispatcher struct {
	db  *store.DB
	hub *Hub

	// TestRelayAddr 仅测试用：把特快通道的投递目标指向本地 mock 中继。
	TestRelayAddr string

	mu   sync.Mutex
	runs map[int64]*runState
}

// New 构造调度器。
func New(db *store.DB, hub *Hub) *Dispatcher {
	return &Dispatcher{db: db, hub: hub, runs: map[int64]*runState{}}
}

// Hub 暴露事件中心。
func (d *Dispatcher) Hub() *Hub { return d.hub }

type runState struct {
	taskID    int64
	cancel    context.CancelFunc
	paused    atomic.Bool
	stopped   atomic.Bool
	active    atomic.Int32
	meter     *RateMeter
	started   time.Time
	done      chan struct{}
	lastEvent atomic.Int64
	lastMS    atomic.Int64
}

// Start 启动任务。任务必须处于 空闲 / 已暂停 / 已停止。
//
// 注意：任务生命周期独立于触发它的 HTTP 请求，因此这里使用独立的根 context，
// 只由 Stop / Shutdown 取消。
func (d *Dispatcher) Start(taskID int64) error {
	d.mu.Lock()
	if st, ok := d.runs[taskID]; ok && st != nil {
		if !st.stopped.Load() {
			d.mu.Unlock()
			return errors.New("任务已在运行")
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	st := &runState{taskID: taskID, cancel: cancel, meter: NewRateMeter(), started: time.Now(), done: make(chan struct{})}
	d.runs[taskID] = st
	d.mu.Unlock()

	go func() {
		defer close(st.done)
		defer func() {
			d.mu.Lock()
			if d.runs[taskID] == st {
				delete(d.runs, taskID)
			}
			d.mu.Unlock()
		}()
		d.run(ctx, st)
	}()
	return nil
}

// Pause 暂停。
func (d *Dispatcher) Pause(taskID int64) error {
	st := d.state(taskID)
	if st == nil {
		return errors.New("任务未在运行")
	}
	st.paused.Store(true)
	return d.db.SetTaskState(context.Background(), taskID, config.TaskPaused)
}

// Resume 继续。
func (d *Dispatcher) Resume(taskID int64) error {
	if st := d.state(taskID); st != nil {
		st.paused.Store(false)
		return d.db.SetTaskState(context.Background(), taskID, config.TaskRunning)
	}
	// 无运行实例：按“继续”语义重新拉起。
	return d.Start(taskID)
}

// Stop 停止。
func (d *Dispatcher) Stop(taskID int64) error {
	st := d.state(taskID)
	if st != nil {
		st.stopped.Store(true)
		st.cancel()
	}
	return d.db.SetTaskState(context.Background(), taskID, config.TaskStopped)
}

// Running 判断是否在跑。
func (d *Dispatcher) Running(taskID int64) bool {
	return d.state(taskID) != nil
}

func (d *Dispatcher) state(taskID int64) *runState {
	d.mu.Lock()
	defer d.mu.Unlock()
	return d.runs[taskID]
}

// Shutdown 停止全部任务（进程退出时调用）。
func (d *Dispatcher) Shutdown() {
	d.mu.Lock()
	var all []*runState
	for _, st := range d.runs {
		all = append(all, st)
	}
	d.mu.Unlock()
	for _, st := range all {
		st.stopped.Store(true)
		st.cancel()
	}
}

// run 是单个任务的执行体。
func (d *Dispatcher) run(ctx context.Context, st *runState) {
	task, err := d.db.TaskByID(ctx, st.taskID)
	if err != nil {
		_ = d.db.SetTaskError(ctx, st.taskID, "任务不存在："+err.Error())
		return
	}
	settings, err := task.TaskSettings()
	if err != nil {
		_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
		_ = d.db.SetTaskError(ctx, st.taskID, "设置解析失败："+err.Error())
		return
	}
	if verr := settings.Validate(); verr != nil {
		_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
		_ = d.db.SetTaskError(ctx, st.taskID, verr.Error())
		d.publish(st, task, config.TaskFailed, verr.Error())
		return
	}
	if task.TemplateID == nil {
		_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
		_ = d.db.SetTaskError(ctx, st.taskID, "未选择模板")
		d.publish(st, task, config.TaskFailed, "未选择模板")
		return
	}
	tpl, err := d.db.GetTemplate(ctx, task.UserID, *task.TemplateID)
	if err != nil {
		_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
		_ = d.db.SetTaskError(ctx, st.taskID, "模板不存在")
		return
	}
	attachments, err := d.db.LoadAttachments(ctx, tpl.ID)
	if err != nil {
		_ = d.db.SetTaskError(ctx, st.taskID, "附件读取失败："+err.Error())
	}
	// 原版在开始任务前也会校验模板（主题/正文/字符集/附件）
	if msg := tplcheck.Validate(tpl, attachments); msg != "" {
		_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
		_ = d.db.SetTaskError(ctx, st.taskID, msg)
		d.publish(st, task, config.TaskFailed, msg)
		return
	}

	// 运行通道
	var frontend *engine.Frontend
	var local *LocalFrontend
	if settings.Mode == config.ModeExpress {
		engCfg, cerr := d.buildEngineConfig(ctx, task, settings)
		if cerr != nil {
			_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
			_ = d.db.SetTaskError(ctx, st.taskID, cerr.Error())
			d.publish(st, task, config.TaskFailed, cerr.Error())
			return
		}
		fe := engine.NewFrontend(engCfg)
		portCh := make(chan int, 1)
		feCtx, feCancel := context.WithCancel(ctx)
		go func() {
			_ = fe.Listen(feCtx, "127.0.0.1:0", func(port int) { portCh <- port })
		}()
		select {
		case port := <-portCh:
			frontend = fe
			defer fe.Close() // 任务结束关闭直投连接池
			local = NewLocalFrontend(port, time.Duration(settings.ConnectTimeout)*time.Second*3)
		case <-time.After(8 * time.Second):
			feCancel()
			_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
			_ = d.db.SetTaskError(ctx, st.taskID, "无法启动引擎前端：端口握手超时")
			return
		case <-ctx.Done():
			feCancel()
			return
		}
		defer feCancel()
	}

	// 通道池（每账户长连接 + 每连接上限）
	var pool *channelPool
	if settings.Mode == config.ModePostOffice {
		accounts, aerr := d.db.EnabledAccounts(ctx, task.UserID)
		if aerr != nil {
			_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
			_ = d.db.SetTaskError(ctx, st.taskID, "读取邮局失败："+aerr.Error())
			return
		}
		if len(accounts) == 0 {
			_ = d.db.SetTaskState(ctx, st.taskID, config.TaskFailed)
			_ = d.db.SetTaskError(ctx, st.taskID, "没有可用的 SMTP 邮局，请先导入并启用")
			d.publish(st, task, config.TaskFailed, "没有可用的 SMTP 邮局，请先导入并启用")
			return
		}
		pool = newChannelPool(accounts, settings.PerAccountConcurrency,
			d.db.AccountSecret,
			time.Duration(settings.ConnectTimeout)*time.Second,
			settings.UTLSProfile, "")
	}

	// 对齐原版「重置本轮」：新任务开始时恢复上一轮被自动停用的账户。
	if err := d.db.ResetRound(ctx, task.UserID); err != nil {
		_ = d.db.SetTaskError(ctx, st.taskID, "重置账户本轮状态失败："+err.Error())
	}

	_ = d.db.SetTaskState(ctx, st.taskID, config.TaskRunning)
	d.publish(st, task, config.TaskRunning, "")

	concurrency := settings.Concurrency
	if concurrency <= 0 {
		concurrency = 1
	}
	limiter := NewLimiter(time.Duration(settings.IntervalMS) * time.Millisecond)
	successSinceBacktest := 0

	batchCap := concurrency * 2
	// 并发闸门：严格限制同时投递的封数（原版「并发线程数」语义）。
	// 之前只用于批量预取，导致实际并行度 = batchCap。
	sem := make(chan struct{}, concurrency)
	runner := &runner{
		d: d, st: st, task: task, settings: settings, tpl: tpl,
		attachments: attachments, pool: pool, local: local, limiter: limiter,
	}

	for {
		if ctx.Err() != nil || st.stopped.Load() {
			break
		}
		if st.paused.Load() {
			select {
			case <-time.After(300 * time.Millisecond):
				continue
			case <-ctx.Done():
			}
			break
		}
		items, err := d.db.ClaimItems(ctx, st.taskID, batchCap)
		if err != nil {
			_ = d.db.SetTaskError(ctx, st.taskID, "取任务项失败："+err.Error())
			break
		}
		if len(items) == 0 {
			break
		}
		var wg sync.WaitGroup
		for _, it := range items {
			wg.Add(1)
			go func(it store.TaskItem) {
				defer wg.Done()
				sem <- struct{}{}
				defer func() { <-sem }()
				// 单封异常不得带崩整个进程：兜底记失败并继续。
				defer func() {
					if rec := recover(); rec != nil {
						_ = d.db.InsertSendLog(context.Background(), store.SendLog{
							TaskID: st.taskID, ItemID: it.ID, Recipient: it.Recipient,
							Stage: "panic", Error: fmt.Sprintf("worker panic: %v", rec),
						})
						_ = d.db.FinishItem(context.Background(), it.ID, config.StateFail, 0,
							fmt.Sprintf("内部错误：%v", rec), "", nil)
					}
				}()
				t0 := time.Now()
				ok := runner.process(ctx, it)
				st.lastMS.Store(time.Since(t0).Milliseconds())
				st.meter.Mark()
				if ok {
					successSinceBacktest++
					if settings.BacktestEnabled && settings.BacktestEvery > 0 &&
						successSinceBacktest%settings.BacktestEvery == 0 {
						runner.backtest(ctx, it)
					}
				}
				d.publishProgress(st, task)
			}(it)
		}
		wg.Wait()
	}

	state := config.TaskDone
	if st.stopped.Load() {
		state = config.TaskStopped
	} else if ctx.Err() != nil {
		state = config.TaskStopped
	}
	_ = frontend
	counters, _ := d.db.RecomputeCounters(context.Background(), st.taskID)
	_ = d.db.UpdateTaskCounters(context.Background(), st.taskID, counters)
	_ = d.db.SetTaskState(context.Background(), st.taskID, state)
	d.publish(st, task, state, "")
}

// publishProgress 推一帧进度（250ms 节流，避免每封都做全表聚合）。
func (d *Dispatcher) publishProgress(st *runState, task store.Task) {
	nowMs := time.Now().UnixMilli()
	last := st.lastEvent.Load()
	if last != 0 && nowMs-last < 250 {
		return
	}
	if !st.lastEvent.CompareAndSwap(last, nowMs) {
		return
	}
	counters, err := d.db.RecomputeCounters(context.Background(), st.taskID)
	if err != nil {
		return
	}
	pm, ps := st.meter.Rates()
	d.hub.Publish(st.taskID, Event{
		Type:           "progress",
		TaskID:         st.taskID,
		State:          task.State,
		Counters:       counters,
		RatePerMinute:  round2(pm),
		RatePerSecond:  round2(ps),
		ActiveThreads:  int(st.active.Load()),
		StageElapsedMS: time.Since(st.started).Milliseconds(),
		RunSeconds:     int64(time.Since(st.started).Seconds()),
		LastMS:         st.lastMS.Load(),
		At:             time.Now().Unix(),
	})
}

func (d *Dispatcher) publish(st *runState, task store.Task, state, msg string) {
	counters, _ := d.db.RecomputeCounters(context.Background(), st.taskID)
	pm, ps := st.meter.Rates()
	d.hub.Publish(st.taskID, Event{
		Type:           "state",
		TaskID:         st.taskID,
		State:          state,
		Counters:       counters,
		RatePerMinute:  round2(pm),
		RatePerSecond:  round2(ps),
		ActiveThreads:  int(st.active.Load()),
		StageElapsedMS: time.Since(st.started).Milliseconds(),
		RunSeconds:     int64(time.Since(st.started).Seconds()),
		Message:        msg,
		At:             time.Now().Unix(),
	})
}

func round2(v float64) float64 {
	return float64(int(v*100+0.5)) / 100
}

// getTaskRaw 在不校验 userID 的情况下取任务（调度器内部用）。
func (d *Dispatcher) getTaskRaw(ctx context.Context, taskID int64) (store.Task, error) {
	return d.db.TaskByID(ctx, taskID)
}

// buildEngineConfig 把用户设置与资产装配成引擎配置。
func (d *Dispatcher) buildEngineConfig(ctx context.Context, task store.Task, s config.Settings) (engine.TaskConfig, error) {
	cfg := engine.Default()
	cfg.TaskID = task.ID
	cfg.Mode = s.Mode
	cfg.DNS = s.FastDNS
	cfg.TLS = s.FastTLS
	cfg.Profile = s.UTLSProfile
	cfg.CertPerConn = s.CertPerConn
	cfg.TimeoutS = s.ConnectTimeout
	cfg.CertCN = "localhost"

	domains, err := d.db.EnabledHELODomains(ctx, task.UserID)
	if err != nil {
		return cfg, fmt.Errorf("读取 HELO 域名池失败：%w", err)
	}
	cfg.HELO = engine.HELOCfg{
		Enabled: s.FastHELO,
		Mode:    s.FastHELOMode,
		Value:   s.FastHELOValue,
		Suffix:  s.FastHELOSuffix,
		Domains: domains,
	}
	if s.FastHELOMode == config.HELOFromFile && len(domains) == 0 {
		return cfg, errors.New("特快模式需指定发件域：HELO 模式为「文件加载域名」但域名池为空")
	}

	if s.FastProxyEnabled {
		proxies, perr := d.db.ListProxies(ctx, task.UserID)
		if perr != nil {
			return cfg, fmt.Errorf("读取代理池失败：%w", perr)
		}
		var urls []string
		for _, p := range proxies {
			if p.Enabled {
				urls = append(urls, p.URL)
			}
		}
		if len(urls) == 0 && s.FastProxy != "" {
			urls = append(urls, s.FastProxy)
		}
		cfg.Proxy = engine.ProxyCfg{Enabled: len(urls) > 0, URLs: urls, RotateEvery: s.FastRotateEvery}
	}

	if s.FastDKIM {
		keys, kerr := d.db.ActiveDKIMKeys(ctx, task.UserID)
		if kerr != nil {
			return cfg, fmt.Errorf("读取 DKIM 密钥失败：%w", kerr)
		}
		for _, k := range keys {
			cfg.DKIM.Keys = append(cfg.DKIM.Keys, engine.DKIMKey{
				Domain:     k.Domain,
				Selector:   k.Selector,
				PrivateKey: k.PrivateKey,
				Wildcard:   k.IsWildcard,
			})
		}
		cfg.DKIM.Enabled = len(cfg.DKIM.Keys) > 0
		cfg.DKIM.Wildcard = s.FastDKIMWildcard
	}

	extra, herr := d.db.ExtraHeaders(ctx, task.UserID)
	if herr != nil {
		return cfg, fmt.Errorf("读取邮件头条目失败：%w", herr)
	}
	cfg.Header = engine.HeaderCfg{DisableMask: s.HeaderDisableMask, Extra: extra}
	cfg.TestRelayAddr = d.TestRelayAddr
	return cfg, nil
}

// runner 承载单任务的投递上下文。
type runner struct {
	d           *Dispatcher
	st          *runState
	task        store.Task
	settings    config.Settings
	tpl         store.Template
	attachments []store.Attachment
	pool        *channelPool
	local       *LocalFrontend
	limiter     *Limiter
}

// process 处理单封，返回是否成功。
func (r *runner) process(ctx context.Context, item store.TaskItem) bool {
	if !r.limiter.Wait(ctx.Done()) {
		return false
	}
	// “活跃线程”只统计真正在投递中的封数（不含排队等待限速的）。
	r.st.active.Add(1)
	defer r.st.active.Add(-1)
	start := time.Now()

	// 选通道
	var (
		account  *store.SMTPAccount
		channel  *deliver.Channel
		from     string
		fromName string
	)
	if r.settings.Mode == config.ModePostOffice {
		if r.pool == nil {
			r.finish(item, config.StateFail, 0, "没有可用的 SMTP 邮局", "", nil, start, store.SendLog{})
			return false
		}
		acc, ch, ok := r.pool.Acquire(ctx)
		if !ok || ch == nil {
			r.finish(item, config.StateFail, 0, "所有邮局均不可用（并发已满或连接失败）", "", nil, start, store.SendLog{})
			return false
		}
		channel = ch
		account = &acc
		from = firstNonEmpty(acc.FromEmail, acc.Username)
		if r.settings.SenderEmailFixed && r.settings.SenderEmail != "" {
			from = r.settings.SenderEmail
		}
		if from == "" || !strings.Contains(from, "@") {
			from = r.settings.SenderUser + "@" + acc.Host
		}
		fromName = firstNonEmpty(r.settings.SenderName, acc.FromName)
	} else {
		domain := heloDomainFor(r.settings)
		from = r.settings.SenderEmail
		if !r.settings.SenderEmailFixed || from == "" {
			if r.settings.SenderUser != "" {
				from = r.settings.SenderUser + "@" + domain
			}
		}
		if from == "" || !strings.Contains(from, "@") {
			from = "noreply@" + domain
		}
		fromName = r.settings.SenderName
	}

	// 渲染（原版：正文 + HTML正文(bool)，以及收件人级自定义变量）
	rcpt := item.Recipient
	_, rcptDomain := splitEmail(rcpt)
	fromDomain := domainOf(from)
	if fromDomain == "" {
		fromDomain = heloDomainFor(r.settings)
	}
	msgID := deliver.NewMessageID(fromDomain)
	boundary := deliver.NewBoundary()
	isHTML := strings.TrimSpace(r.tpl.HTMLBody) != "" || r.tpl.HTMLAsBody

	vctx := &vars.Context{
		SenderName:       fromName,
		SenderEmail:      from,
		SenderLocal:      localPart(from),
		SenderDomain:     fromDomain,
		ReplyTo:          from,
		ReturnPath:       from,
		ToEmail:          rcpt,
		ToName:           item.RcptName,
		ToDomain:         rcptDomain,
		Seq:              item.Seq,
		BatchID:          fmt.Sprintf("T%d", r.task.ID),
		MailID:           fmt.Sprintf("T%d-%d", r.task.ID, item.Seq),
		MessageID:        msgID,
		TaskID:           r.task.ID,
		Boundary:         boundary,
		Charset:          r.tpl.Charset,
		TransferEncoding: r.tpl.TransferEncoding,
		LocalIP:          localIP(),
		IsHTML:           isHTML,
		ThreatScore:      0,
		Extra:            item.Vars,
	}
	if len(r.attachments) > 0 {
		vctx.Attachment = r.attachments[0].FileName
		vctx.AttachmentName = r.attachments[0].FileName
	}
	renderer := vars.New()
	subject := renderer.Render(r.tpl.Subject, vctx).Text
	textBody := renderer.Render(r.tpl.TextBody, vctx).Text
	htmlBody := renderer.Render(r.tpl.HTMLBody, vctx).Text
	if r.tpl.HTMLAsBody && strings.TrimSpace(htmlBody) == "" {
		// 勾选「正文按 HTML 发送」：正文即 HTML，不再重复发一份纯文本
		htmlBody = textBody
		textBody = ""
	}

	msg := &deliver.Message{
		From:      from,
		FromName:  fromName,
		To:        rcpt,
		ReplyTo:   from,
		Subject:   subject,
		Text:      textBody,
		HTML:      htmlBody,
		Charset:   firstNonEmpty(r.tpl.Charset, "UTF-8"),
		Encoding:  firstNonEmpty(r.tpl.TransferEncoding, "base64"),
		Mask:      r.settings.HeaderDisableMask,
		Perturb:   r.settings.HTMLPerturb,
		MessageID: msgID,
		Boundary:  boundary,
		// 对齐原版 GetJitteredDate：Date 头做随机抖动，避免整批同秒。
		Date: deliver.JitteredDate(time.Now()),
	}
	for _, a := range r.attachments {
		msg.Attachments = append(msg.Attachments, deliver.Attachment{
			FileName: a.FileName,
			MIMEType: a.MIMEType,
			Data:     a.Data,
		})
	}
	built, berr := msg.Build()
	if berr != nil {
		r.finish(item, config.StateFail, 0, "组包失败："+berr.Error(), "", accountID(account), start, store.SendLog{})
		return false
	}
	logEntry := store.SendLog{
		TaskID:    r.task.ID,
		ItemID:    item.ID,
		Recipient: rcpt,
	}

	var code int
	var errText, stage, mxHost, smtpIP, heloName, tlsProfile, ja3 string
	var retryable, noSuch bool
	var ok bool

	if r.settings.Mode == config.ModePostOffice {
		if account == nil {
			r.finish(item, config.StateFail, 0, "邮局不可用", msgID, nil, start, logEntry)
			return false
		}
		res := channel.Deliver(from, []string{rcpt}, built)
		defer func(ok bool) { r.pool.Release(account.ID, channel, ok) }(res.OK)
		ok, code, errText = res.OK, res.Code, res.Error
		retryable, noSuch = res.Retryable, res.NoSuchUser
		stage, mxHost, smtpIP = res.Stage, account.Addr(), res.SMTPIP
		if len(res.MXTried) > 1 {
			res.Error = strings.TrimSpace(res.Error + " | 尝试：" + strings.Join(res.MXTried, ", "))
		}
		heloName, tlsProfile, ja3 = res.HELO, res.Profile, res.JA3
		// 记录后量子协商与会话复用（对齐原版 记录无量子 / injectSession 的观察口径）
		if res.Curve != "" {
			tlsProfile = tlsProfile + "/" + res.Curve
		}
		if res.Resumed {
			tlsProfile += "+resume"
		}
		if res.Quantum {
			tlsProfile += "+pq"
		}
		logEntry.Account = account.Name
		_ = r.d.db.MarkAccountResult(ctx, account.ID, res.OK, r.settings.FailThreshold)
	} else {
		if r.local == nil {
			// 防御：模式与通道不一致时不得空指针崩进程。
			r.finish(item, config.StateFail, 0, "引擎前端未就绪：发件模式与投递通道不一致，请检查设置", "", nil, start, logEntry)
			return false
		}
		res, lerr := r.local.Send(from, []string{rcpt}, built)
		if lerr != nil {
			errText = "本地引擎错误：" + lerr.Error()
			stage = "engine"
			retryable = true
		} else {
			code = res.Code
			ok = code == 250 || code == 251
			if !ok {
				errText = res.Reply
				stage = "engine"
				retryable = code >= 400 && code < 500
				noSuch = code == 550 || code == 551 || code == 553
			}
			mxHost = firstFieldAfter(res.Reply, "MX=")
			ja3 = firstFieldAfter(res.Reply, "JA3=")
			tlsProfile = firstFieldAfter(res.Reply, "TLS=")
		}
	}

	logEntry.MXHost = mxHost
	logEntry.SMTPIP = smtpIP
	logEntry.HELO = heloName
	logEntry.TLSProfile = tlsProfile
	logEntry.JA3 = ja3
	logEntry.Stage = stage
	logEntry.Code = code
	logEntry.OK = ok
	logEntry.ElapsedMS = time.Since(start).Milliseconds()
	logEntry.Error = errText

	// 终态判定
	switch {
	case ok:
		r.finish(item, config.StateOK, code, "", msgID, accountID(account), start, logEntry)
		return true
	case noSuch:
		r.finish(item, config.StateNoSuch, code, errText, msgID, accountID(account), start, logEntry)
		return false
	case retryable && item.Attempts < r.settings.Retries:
		_ = r.d.db.RequeueItem(ctx, item.ID, errText)
		_ = r.d.db.InsertSendLog(ctx, logEntry)
		return false
	default:
		r.finish(item, config.StateFail, code, errText, msgID, accountID(account), start, logEntry)
		return false
	}
}

// finish 落终态 + 明细。
func (r *runner) finish(item store.TaskItem, state string, code int, errMsg, msgID string, accID *int64, start time.Time, logEntry store.SendLog) {
	_ = r.d.db.FinishItem(context.Background(), item.ID, state, code, errMsg, msgID, accID)
	if logEntry.Stage == "" {
		logEntry.Stage = "client"
	}
	if logEntry.TaskID == 0 {
		logEntry.TaskID = r.task.ID
	}
	if logEntry.ItemID == 0 {
		logEntry.ItemID = item.ID
	}
	if logEntry.Recipient == "" {
		logEntry.Recipient = item.Recipient
	}
	logEntry.Code = code
	logEntry.OK = state == config.StateOK
	logEntry.Error = errMsg
	if logEntry.ElapsedMS == 0 {
		logEntry.ElapsedMS = time.Since(start).Milliseconds()
	}
	_ = r.d.db.InsertSendLog(context.Background(), logEntry)
}

// backtest 发一封回测邮件到指定邮箱。
func (r *runner) backtest(ctx context.Context, item store.TaskItem) {
	to := r.settings.BacktestEmail
	if to == "" {
		return
	}
	from := r.settings.SenderEmail
	if from == "" {
		from = "noreply@" + heloDomainFor(r.settings)
	}
	msg := &deliver.Message{
		From:     from,
		FromName: r.settings.SenderName,
		To:       to,
		Subject:  "回测 BT-" + r.task.Name,
		Text:     "回测邮件，用于验证投递链路。任务 " + r.task.Name + "，序号 " + itoa(item.Seq),
		Charset:  "UTF-8",
		Encoding: "base64",
		Mask:     r.settings.HeaderDisableMask,
	}
	built, err := msg.Build()
	log := store.BacktestLog{TaskID: r.task.ID, ItemSeq: item.Seq, Recipient: to}
	if err != nil {
		log.Error = err.Error()
		_ = r.d.db.InsertBacktestLog(ctx, log)
		return
	}
	if r.settings.Mode == config.ModeExpress && r.local != nil {
		res, serr := r.local.Send(from, []string{to}, built)
		if serr != nil {
			log.Error = serr.Error()
		} else {
			log.OK = res.Code == 250
			log.Code = res.Code
			if !log.OK {
				log.Error = res.Reply
			}
		}
	} else if r.pool != nil {
		acc, ch, ok := r.pool.Acquire(ctx)
		if !ok || ch == nil {
			log.Error = "无可用邮局"
			_ = r.d.db.InsertBacktestLog(ctx, log)
			return
		}
		res := ch.Deliver(from, []string{to}, built)
		r.pool.Release(acc.ID, ch, res.OK)
		log.OK, log.Code, log.Error = res.OK, res.Code, res.Error
	}
	_ = r.d.db.InsertBacktestLog(ctx, log)
}

// ── 通道池（对齐原版 Core.通道池 / 账户池）──

// relayChannel 是一个账户下的一条可复用发件通道。
type relayChannel struct {
	acc  store.SMTPAccount
	ch   *deliver.Channel
	busy bool
}

// channelPool 为每个邮局账户维持至多 perAccount 条通道，
// 通道在「每连接上限」内复用，达上限或失败后重建。
type channelPool struct {
	mu       sync.Mutex
	accounts []store.SMTPAccount
	slots    map[int64][]*relayChannel
	limit    int
	perConn  int
	rr       int

	secretFn func(ctx context.Context, accountID int64) (string, error)
	timeout  time.Duration
	profile  string
	proxy    string
}

func newChannelPool(accounts []store.SMTPAccount, perAccount int, secretFn func(context.Context, int64) (string, error), timeout time.Duration, profile, proxy string) *channelPool {
	if perAccount <= 0 {
		perAccount = 1
	}
	return &channelPool{
		accounts: accounts,
		slots:    map[int64][]*relayChannel{},
		limit:    perAccount,
		secretFn: secretFn,
		timeout:  timeout,
		profile:  profile,
		proxy:    proxy,
	}
}

// Acquire 借出一条可用通道；必要时新建。返回 false 表示所有账户都不可用。
func (p *channelPool) Acquire(ctx context.Context) (store.SMTPAccount, *deliver.Channel, bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	n := len(p.accounts)
	if n == 0 {
		return store.SMTPAccount{}, nil, false
	}
	for i := 0; i < n; i++ {
		acc := p.accounts[(p.rr+i)%n]
		list := p.slots[acc.ID]
		// 先找空闲且可复用的槽
		for _, slot := range list {
			if slot.busy {
				continue
			}
			if slot.ch != nil && slot.ch.Usable() {
				slot.busy = true
				p.rr = (p.rr + i + 1) % n
				return acc, slot.ch, true
			}
			if slot.ch != nil {
				slot.ch.Close()
				slot.ch = nil
			}
		}
		// 找空槽（未满）或新建槽
		var slot *relayChannel
		for _, sl := range list {
			if !sl.busy && sl.ch == nil {
				slot = sl
				break
			}
		}
		if slot == nil {
			if len(list) >= p.limit {
				continue
			}
			slot = &relayChannel{acc: acc}
			p.slots[acc.ID] = append(p.slots[acc.ID], slot)
		}
		ch, ok := p.openLocked(ctx, acc)
		if !ok {
			// 该账户本轮不可用，试下一个
			p.slots[acc.ID] = removeSlot(p.slots[acc.ID], slot)
			continue
		}
		slot.ch = ch
		slot.busy = true
		p.rr = (p.rr + i + 1) % n
		return acc, ch, true
	}
	return store.SMTPAccount{}, nil, false
}

// openLocked 建立一条通道（调用方需持锁；网络耗时在锁内，简化实现换取一致性）。
func (p *channelPool) openLocked(ctx context.Context, acc store.SMTPAccount) (*deliver.Channel, bool) {
	secret := ""
	if p.secretFn != nil {
		s, err := p.secretFn(ctx, acc.ID)
		if err != nil {
			return nil, false
		}
		secret = s
	}
	var auth *deliver.Auth
	if acc.Username != "" && secret != "" {
		auth = &deliver.Auth{Username: acc.Username, Password: secret}
	}
	ch, res := deliver.OpenChannel(ctx, deliver.ChannelOptions{
		HostPort: acc.Addr(),
		Auth:     auth,
		TLSMode:  acc.Encryption,
		Profile:  p.profile,
		Proxy:    p.proxy,
		Timeout:  p.timeout,
		Hello:    "localhost",
		// 每连接上限按账户配置（原版 SMTP账户.每连接上限），0 表示不限。
		PerConn: acc.PerConnLimit,
		Label:   acc.Name,
	})
	if ch == nil {
		_ = res
		return nil, false
	}
	return ch, true
}

// Release 归还通道：可复用则保留，否则关闭。
func (p *channelPool) Release(accountID int64, ch *deliver.Channel, ok bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	list := p.slots[accountID]
	for _, slot := range list {
		if slot.ch != ch {
			continue
		}
		slot.busy = false
		if ok && ch != nil && ch.Usable() {
			if err := ch.Reset(); err != nil {
				ch.Close()
				slot.ch = nil
			}
			return
		}
		if ch != nil {
			ch.Close()
		}
		slot.ch = nil
		return
	}
	if ch != nil {
		ch.Close()
	}
}

// Close 关闭全部通道。
func (p *channelPool) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, list := range p.slots {
		for _, slot := range list {
			if slot.ch != nil {
				slot.ch.Close()
				slot.ch = nil
			}
		}
	}
}

func removeSlot(list []*relayChannel, target *relayChannel) []*relayChannel {
	out := list[:0]
	for _, s := range list {
		if s != target {
			out = append(out, s)
		}
	}
	return out
}

// ── 小工具 ──

func accountID(a *store.SMTPAccount) *int64 {
	if a == nil {
		return nil
	}
	id := a.ID
	return &id
}

func heloDomainFor(s config.Settings) string {
	if s.FastHELOMode == config.HELOSpecified && s.FastHELOValue != "" {
		return strings.Trim(strings.TrimSpace(s.FastHELOValue), ".")
	}
	return "localhost.localdomain"
}

func splitEmail(addr string) (local, domain string) {
	at := strings.LastIndex(addr, "@")
	if at < 0 {
		return addr, ""
	}
	return addr[:at], addr[at+1:]
}

func localPart(addr string) string {
	l, _ := splitEmail(addr)
	return l
}

func domainOf(addr string) string {
	_, d := splitEmail(addr)
	return d
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}

// firstFieldAfter 在响应文本里找 `key` 之后的第一个空白分隔字段。
func firstFieldAfter(reply, key string) string {
	i := strings.Index(reply, key)
	if i < 0 {
		return ""
	}
	fields := strings.Fields(reply[i+len(key):])
	if len(fields) == 0 {
		return ""
	}
	return strings.Trim(fields[0], ",;")
}

func itoa(i int) string { return fmt.Sprintf("%d", i) }

// localIP 返回本机出口地址（原版 变量服务.取本机IP 的等价实现）。
var localIPOnce = sync.OnceValue(func() string {
	conn, err := net.Dial("udp", "8.8.8.8:80")
	if err != nil {
		return "127.0.0.1"
	}
	defer conn.Close()
	if addr, ok := conn.LocalAddr().(*net.UDPAddr); ok {
		return addr.IP.String()
	}
	return "127.0.0.1"
})

func localIP() string { return localIPOnce() }
