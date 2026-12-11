package store

import (
	"time"
)

// User 是账号。
type User struct {
	ID           int64  `json:"id"`
	Email        string `json:"email"`
	DisplayName  string `json:"display_name"`
	Role         string `json:"role"`
	Disabled     bool   `json:"disabled"`
	CreatedAt    int64  `json:"created_at"`
	PasswordHash string `json:"-"`
}

// IsAdmin 判断角色。
func (u User) IsAdmin() bool { return u.Role == "admin" }

// SMTPAccount 是邮局账户。
type SMTPAccount struct {
	ID           int64  `json:"id"`
	UserID       int64  `json:"user_id"`
	Name         string `json:"name"`
	Host         string `json:"host"`
	Port         int    `json:"port"`
	Encryption   string `json:"encryption"`
	Username     string `json:"username"`
	Password     string `json:"password,omitempty"` // 仅写入时使用
	HasPassword  bool   `json:"has_password"`
	FromEmail    string `json:"from_email"`
	FromName     string `json:"from_name"`
	PerConnLimit int    `json:"per_conn_limit"`
	SendLimit    int    `json:"send_limit"`
	SentCount    int    `json:"sent_count"`
	FailCount    int    `json:"fail_count"`
	Enabled      bool   `json:"enabled"`
	CreatedAt    int64  `json:"created_at"`
}

// Addr 返回 host:port。
func (a SMTPAccount) Addr() string {
	return a.Host + ":" + itoa(a.Port)
}

// Proxy 是 SOCKS5 出口。
type Proxy struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	URL       string `json:"url"`
	Label     string `json:"label"`
	Enabled   bool   `json:"enabled"`
	FailCount int    `json:"fail_count"`
	OKCount   int    `json:"ok_count"`
	CreatedAt int64  `json:"created_at"`
}

// HELODomain 是 HELO 域名池条目。
type HELODomain struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Domain    string `json:"domain"`
	IsReal    bool   `json:"is_real"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"created_at"`
}

// DKIMKey 是 DKIM 密钥记录（私钥不直接出参）。
type DKIMKey struct {
	ID         int64  `json:"id"`
	UserID     int64  `json:"user_id"`
	Domain     string `json:"domain"`
	Selector   string `json:"selector"`
	IsWildcard bool   `json:"is_wildcard"`
	PublicDNS  string `json:"public_dns"`
	Active     bool   `json:"active"`
	CreatedAt  int64  `json:"created_at"`
	// 仅内部使用
	PrivateKey string `json:"-"`
}

// Attachment 是模板附件元信息。
type Attachment struct {
	ID         int64  `json:"id"`
	TemplateID int64  `json:"template_id"`
	FileName   string `json:"file_name"`
	MIMEType   string `json:"mime_type"`
	SizeBytes  int64  `json:"size_bytes"`
	CreatedAt  int64  `json:"created_at"`
	// Data 只在需要投递时加载
	Data []byte `json:"-"`
}

// Template 是邮件模板。
type Template struct {
	ID               int64        `json:"id"`
	UserID           int64        `json:"user_id"`
	Name             string       `json:"name"`
	Subject          string       `json:"subject"`
	TextBody         string       `json:"text_body"`
	HTMLBody         string       `json:"html_body"`
	Charset          string       `json:"charset"`
	TransferEncoding string       `json:"transfer_encoding"`
	HeadersJSON      string       `json:"headers_json"`
	HTMLAsBody       bool         `json:"html_as_body"`
	CreatedAt        int64        `json:"created_at"`
	UpdatedAt        int64        `json:"updated_at"`
	Attachments      []Attachment `json:"attachments,omitempty"`
}

// HeaderItem 是自定义邮件头条目。
type HeaderItem struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Name      string `json:"name"`
	Value     string `json:"value"`
	Enabled   bool   `json:"enabled"`
	CreatedAt int64  `json:"created_at"`
}

// List 是收件人列表。
type List struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Name      string `json:"name"`
	Source    string `json:"source"`
	Count     int    `json:"count"`
	CreatedAt int64  `json:"created_at"`
}

// Recipient 是单个收件人。
type Recipient struct {
	ID        int64  `json:"id"`
	ListID    int64  `json:"list_id"`
	Email     string `json:"email"`
	NormEmail string `json:"norm_email"`
	Name      string `json:"name"`
	Valid     bool   `json:"valid"`
	Status    string `json:"status"`
	CreatedAt int64  `json:"created_at"`
}

// Task 是发送任务。
type Task struct {
	ID           int64  `json:"id"`
	UserID       int64  `json:"user_id"`
	Name         string `json:"name"`
	Mode         string `json:"mode"`
	State        string `json:"state"`
	TemplateID   *int64 `json:"template_id"`
	ListID       *int64 `json:"list_id"`
	SettingsJSON string `json:"settings_json"`
	CountersJSON string `json:"counters_json"`
	Total        int    `json:"total"`
	CreatedAt    int64  `json:"created_at"`
	StartedAt    *int64 `json:"started_at"`
	EndedAt      *int64 `json:"ended_at"`
	LastError    string `json:"last_error"`
}

// TaskItem 是任务内的单封记录。
type TaskItem struct {
	ID        int64  `json:"id"`
	TaskID    int64  `json:"task_id"`
	Seq       int    `json:"seq"`
	Recipient string `json:"recipient"`
	RcptName  string `json:"rcpt_name"`
	Vars      map[string]string `json:"vars,omitempty"`
	State     string `json:"state"`
	Attempts  int    `json:"attempts"`
	LastCode  int    `json:"last_code"`
	LastError string `json:"last_error"`
	AccountID *int64 `json:"account_id"`
	MessageID string `json:"message_id"`
	UpdatedAt int64  `json:"updated_at"`
}

// SendLog 是一次投递明细。
type SendLog struct {
	ID         int64  `json:"id"`
	TaskID     int64  `json:"task_id"`
	ItemID     int64  `json:"item_id"`
	Recipient  string `json:"recipient"`
	Account    string `json:"account"`
	MXHost     string `json:"mx_host"`
	SMTPIP     string `json:"smtp_ip"`
	HELO       string `json:"helo"`
	TLSProfile string `json:"tls_profile"`
	JA3        string `json:"ja3"`
	Stage      string `json:"stage"`
	Code       int    `json:"code"`
	OK         bool   `json:"ok"`
	ElapsedMS  int64  `json:"elapsed_ms"`
	Error      string `json:"error"`
	At         int64  `json:"at"`
}

// BacktestLog 是回测记录。
type BacktestLog struct {
	ID        int64  `json:"id"`
	TaskID    int64  `json:"task_id"`
	ItemSeq   int    `json:"item_seq"`
	Recipient string `json:"recipient"`
	OK        bool   `json:"ok"`
	Code      int    `json:"code"`
	Error     string `json:"error"`
	At        int64  `json:"at"`
}

// ProbeRun 是一次探测作业。
type ProbeRun struct {
	ID        int64  `json:"id"`
	UserID    int64  `json:"user_id"`
	Kind      string `json:"kind"`
	Input     string `json:"input"`
	State     string `json:"state"`
	Total     int    `json:"total"`
	Done      int    `json:"done"`
	CreatedAt int64  `json:"created_at"`
	EndedAt   *int64 `json:"ended_at"`
}

// ProbeResult 是探测单行结果（字段与报告统一结构一致）。
type ProbeResult struct {
	ID         int64  `json:"id"`
	RunID      int64  `json:"run_id"`
	Host       string `json:"host"`
	MX         string `json:"mx"`
	IP         string `json:"ip"`
	Proxy      string `json:"proxy"`
	OK         bool   `json:"ok"`
	Code       int    `json:"code"`
	TLSVersion string `json:"tls_version"`
	JA3        string `json:"ja3"`
	Quantum    bool   `json:"quantum"`
	ElapsedMS  int64  `json:"elapsed_ms"`
	Error      string `json:"error"`
}

// AuditLog 是操作审计。
type AuditLog struct {
	ID      int64  `json:"id"`
	UserID  *int64 `json:"user_id"`
	Action  string `json:"action"`
	Target  string `json:"target"`
	Payload string `json:"payload"`
	IP      string `json:"ip"`
	At      int64  `json:"at"`
}

// Counters 是任务统计快照。
type Counters struct {
	Total      int `json:"total"`
	Pending    int `json:"pending"`
	Sending    int `json:"sending"`
	OK         int `json:"ok"`
	Fail       int `json:"fail"`
	NoSuch     int `json:"no_such"`
	Attempts   int `json:"attempts"`
	BacktestOK int `json:"backtest_ok"`
	BacktestNg int `json:"backtest_ng"`
}

// AccountCfg 把账户转成引擎可用的中继配置。
func (a SMTPAccount) RelayConfig() (addr, user, pass, from string) {
	return a.Addr(), a.Username, a.Password, a.FromEmail
}

func itoa(i int) string {
	if i == 0 {
		return "0"
	}
	neg := i < 0
	if neg {
		i = -i
	}
	var b [20]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	if neg {
		p--
		b[p] = '-'
	}
	return string(b[p:])
}

var _ = time.Now
