package deliver_test

import (
	"context"
	"strings"
	"testing"
	"time"

	dl "github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/deliver"
	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/testutil"
)

func msgBytes() []byte {
	return []byte("From: a@example.com\r\nTo: b@example.org\r\nSubject: s\r\n\r\nhello\r\n")
}

func newPool(t *testing.T, quota, perHost int) (*dl.FastPool, *testutil.MockSMTP) {
	t.Helper()
	mock, err := testutil.StartMockSMTP()
	if err != nil {
		t.Fatalf("mock: %v", err)
	}
	t.Cleanup(mock.Close)
	pool := dl.NewFastPool(dl.FastPoolOptions{
		PerHost: perHost,
		Quota:   quota,
		Timeout: 5 * time.Second,
		TLSMode: "无",
	})
	t.Cleanup(pool.Close)
	return pool, mock
}

// TestFastPoolReuse 同一 (MX 主机, HELO) 连续借还应复用同一条连接。
func TestFastPoolReuse(t *testing.T) {
	// 配额给足（原版 0 会被夹成 1），验证连接确实被复用
	pool, mock := newPool(t, 100, 4)
	ctx := context.Background()
	host := mock.Host() + ":" + itoaT(mock.Port())

	for i := 0; i < 3; i++ {
		ch, err := pool.Borrow(ctx, host, "helo.example.com", "")
		if err != nil {
			t.Fatalf("第 %d 次 Borrow: %v", i+1, err)
		}
		res := ch.Deliver("a@example.com", []string{"b@example.org"}, msgBytes())
		if !res.OK {
			t.Fatalf("第 %d 封投递失败：%+v", i+1, res)
		}
		pool.Return(host, "helo.example.com", ch, res.OK)
	}
	if got := mock.Conns(); got != 1 {
		t.Fatalf("应按 (主机,HELO) 复用同一条连接，实际建了 %d 条", got)
	}
	hosts, conns := pool.Stats()
	if hosts != 1 || conns != 1 {
		t.Fatalf("池规模异常：hosts=%d conns=%d", hosts, conns)
	}
	if len(mock.Received()) != 3 {
		t.Fatalf("应收到 3 封，实际 %d", len(mock.Received()))
	}
}

// TestFastPoolQuota 每连接配额到顶后自动换新连接（= 特快轮换间隔）。
func TestFastPoolQuota(t *testing.T) {
	pool, mock := newPool(t, 2, 4)
	ctx := context.Background()
	host := mock.Host() + ":" + itoaT(mock.Port())

	for i := 0; i < 5; i++ {
		ch, err := pool.Borrow(ctx, host, "helo.example.com", "")
		if err != nil {
			t.Fatalf("Borrow: %v", err)
		}
		res := ch.Deliver("a@example.com", []string{"b@example.org"}, msgBytes())
		if !res.OK {
			t.Fatalf("投递失败：%+v", res)
		}
		pool.Return(host, "helo.example.com", ch, res.OK)
	}
	// 5 封 / 每连接 2 封 → 3 条连接
	if got := mock.Conns(); got != 3 {
		t.Fatalf("配额 2 时应建 3 条连接，实际 %d", got)
	}
}

// TestFastPoolSeparateByHELO 不同 HELO 属于不同池，互不共用连接。
func TestFastPoolSeparateByHELO(t *testing.T) {
	pool, mock := newPool(t, 100, 4)
	ctx := context.Background()
	host := mock.Host() + ":" + itoaT(mock.Port())

	for _, h := range []string{"a.example.net", "b.example.net"} {
		ch, err := pool.Borrow(ctx, host, h, "")
		if err != nil {
			t.Fatalf("Borrow(%s): %v", h, err)
		}
		res := ch.Deliver("a@example.com", []string{"b@example.org"}, msgBytes())
		pool.Return(host, h, ch, res.OK)
	}
	if got := mock.Conns(); got != 2 {
		t.Fatalf("不同 HELO 应各自建连，实际 %d 条", got)
	}
	if hosts, _ := pool.Stats(); hosts != 2 {
		t.Fatalf("应有 2 个主机池，实际 %d", hosts)
	}
}

// TestFastPoolDiscardOnFailure 失败连接不回池，下次重建。
func TestFastPoolDiscardOnFailure(t *testing.T) {
	pool, mock := newPool(t, 100, 4)
	ctx := context.Background()
	host := mock.Host() + ":" + itoaT(mock.Port())

	ch, err := pool.Borrow(ctx, host, "h.example.com", "")
	if err != nil {
		t.Fatalf("Borrow: %v", err)
	}
	// 主动标记失败：连接应被丢弃
	pool.Return(host, "h.example.com", ch, false)
	ch2, err := pool.Borrow(ctx, host, "h.example.com", "")
	if err != nil {
		t.Fatalf("Borrow 2: %v", err)
	}
	if ch2 == ch {
		t.Fatal("失败连接不应被复用")
	}
	if got := mock.Conns(); got != 2 {
		t.Fatalf("应重建连接，实际 %d 条", got)
	}
}

// TestPoolKey 键格式与 IL 一致：host|helo 小写。
func TestPoolKey(t *testing.T) {
	if got := dl.PoolKey(" MX1.Example.COM ", " Helo.Example "); got != "mx1.example.com|helo.example" {
		t.Fatalf("键格式不符：%q", got)
	}
	if !strings.Contains(dl.PoolKey("a", "b"), "|") {
		t.Fatal("键必须含分隔符 |")
	}
}

func itoaT(i int) string {
	if i == 0 {
		return "0"
	}
	var b [8]byte
	p := len(b)
	for i > 0 {
		p--
		b[p] = byte('0' + i%10)
		i /= 10
	}
	return string(b[p:])
}
