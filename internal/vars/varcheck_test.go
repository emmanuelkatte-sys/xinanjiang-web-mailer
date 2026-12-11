package vars

import (
	"testing"
	"time"
)

func TestCoverage(t *testing.T) {
	names := []string{
		"sender","sender_name","sender_name_b64","from_name","from_name_b64","sender_email","from_email",
		"sender_domain","from_domain","sender_localpart","sender_user","random_username",
		"to_email","to_name","to_domain","reply_to","recipient_email","recipient_name","recipient_user",
		"recipient_domain","recipient_localpart","envelope_from","envelope_to","return_path","mail_from","rcpt_to",
		"subject","subject_b64","body","text","html","content","content_type","content_transfer_encoding",
		"encoding","charset","boundary","mime_boundary","filename","attachment","attachment_name",
		"helo","ehlo","hostname","fqdn","server_hostname","mx_domain","mx_host","smtp_ip","server_ip","remote_ip","local_ip","ip",
		"message_id","msgid","uuid","guid","random_uuid","session_id","request_id","trace_id","queue_id",
		"task_id","id","index","sequence","counter","batch_id","mail_id",
		"random","random_id","random_token","random_hex","random_number","number_random","random_text",
		"random_alnum","random_upper","random_upper_alnum","random_lower","random_lower_alnum",
		"username","username_random","person_name","first_name","last_name","random_name","random_fullname",
		"date","time","datetime","timestamp","unix_timestamp","rfc_date","rfc2822_date","mail_date",
		"year","yyyy","month","mm","day","dd","hour","minute","second","ss","weekday","timezone",
		"threatscore","threat_score","city","country","company","address","phone","seq",
	}
	r := New()
	c := &Context{ToEmail: "a@b.co", SenderEmail: "s@d.co", Now: nowForTest()}
	missing := []string{}
	for _, n := range names {
		if res := r.Render("{"+n+"}", c); len(res.Unknown) > 0 {
			missing = append(missing, n)
		}
	}
	if len(missing) > 0 {
		t.Fatalf("未实现 %d 个：%v", len(missing), missing)
	}
	t.Logf("已覆盖 %d 个变量", len(names))
}

func nowForTest() time.Time { return time.Date(2026, 12, 11, 10, 30, 0, 0, time.FixedZone("CST", 8*3600)) }
