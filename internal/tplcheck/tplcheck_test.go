package tplcheck

import (
	"strings"
	"testing"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
)

func base() store.Template {
	return store.Template{Name: "t", Subject: "s", TextBody: "b", Charset: "UTF-8", TransferEncoding: "base64"}
}

func TestValidate(t *testing.T) {
	if msg := Validate(base(), nil); msg != "" {
		t.Fatalf("合法模板不应报错：%s", msg)
	}

	cases := []struct {
		mut  func(*store.Template)
		want string
	}{
		{func(x *store.Template) { x.Subject = "  " }, "邮件主题为空"},
		{func(x *store.Template) { x.TextBody = "" }, "邮件正文为空"},
		{func(x *store.Template) { x.TextBody = ""; x.HTMLBody = "<p>x</p>" }, ""},
		{func(x *store.Template) { x.Charset = "utf-7" }, "不支持的字符集：utf-7"},
		{func(x *store.Template) { x.TransferEncoding = "uuencode" }, "不支持的传输编码：uuencode"},
		{func(x *store.Template) { x.Charset = "" }, ""},
	}
	for _, c := range cases {
		tpl := base()
		c.mut(&tpl)
		got := Validate(tpl, nil)
		if c.want == "" {
			if got != "" {
				t.Fatalf("期望通过，实际 %q", got)
			}
			continue
		}
		if !strings.Contains(got, c.want) {
			t.Fatalf("期望含 %q，实际 %q", c.want, got)
		}
	}
}

func TestValidateAttachments(t *testing.T) {
	atts := []store.Attachment{{ID: 3, FileName: "", SizeBytes: 0}}
	if msg := Validate(base(), atts); !strings.Contains(msg, "附件不存在") {
		t.Fatalf("空附件应报错：%q", msg)
	}
	ok := []store.Attachment{{ID: 4, FileName: "a.pdf", SizeBytes: 10}}
	if msg := Validate(base(), ok); msg != "" {
		t.Fatalf("正常附件不应报错：%q", msg)
	}
}
