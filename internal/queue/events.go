// Package queue 是任务调度层：并发、限速、重试、池轮换、回测与 SSE 事件。
package queue

import (
	"encoding/json"
	"sync"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/store"
)

// Event 是推给前端的一帧进度。
type Event struct {
	Type           string         `json:"type"`
	TaskID         int64          `json:"task_id"`
	State          string         `json:"state"`
	Counters       store.Counters `json:"counters"`
	RatePerMinute  float64        `json:"rate_per_minute"`
	RatePerSecond  float64        `json:"rate_per_second"`
	ActiveThreads  int            `json:"active_threads"`
	StageElapsedMS int64          `json:"stage_elapsed_ms"`
	LastMS         int64          `json:"last_ms"`
	RunSeconds     int64          `json:"run_seconds"`
	Message        string         `json:"message,omitempty"`
	At             int64          `json:"at"`
}

// Hub 按任务广播事件。
type Hub struct {
	mu   sync.RWMutex
	subs map[int64]map[chan []byte]struct{}
	last map[int64][]byte // 最近一帧，用于新订阅者立即拿到现状
}

// NewHub 构造。
func NewHub() *Hub {
	return &Hub{subs: map[int64]map[chan []byte]struct{}{}, last: map[int64][]byte{}}
}

// Publish 广播一帧。
func (h *Hub) Publish(taskID int64, e Event) {
	raw, err := json.Marshal(e)
	if err != nil {
		return
	}
	h.mu.Lock()
	h.last[taskID] = raw
	chans := make([]chan []byte, 0, len(h.subs[taskID]))
	for ch := range h.subs[taskID] {
		chans = append(chans, ch)
	}
	h.mu.Unlock()
	for _, ch := range chans {
		select {
		case ch <- raw:
		default:
			// 慢消费者丢弃本帧，避免阻塞投递。
		}
	}
}

// Subscribe 订阅任务事件，返回通道与取消函数。
func (h *Hub) Subscribe(taskID int64) (<-chan []byte, func()) {
	ch := make(chan []byte, 16)
	h.mu.Lock()
	if h.subs[taskID] == nil {
		h.subs[taskID] = map[chan []byte]struct{}{}
	}
	h.subs[taskID][ch] = struct{}{}
	last := h.last[taskID]
	h.mu.Unlock()

	if last != nil {
		select {
		case ch <- last:
		default:
		}
	}
	cancel := func() {
		h.mu.Lock()
		if set, ok := h.subs[taskID]; ok {
			delete(set, ch)
			if len(set) == 0 {
				delete(h.subs, taskID)
			}
		}
		h.mu.Unlock()
		close(ch)
	}
	return ch, cancel
}

// RateMeter 用滑动窗口估算每分钟/每秒速率。
type RateMeter struct {
	mu     sync.Mutex
	window []time.Time
	span   time.Duration
}

// NewRateMeter 构造一分钟窗口。
func NewRateMeter() *RateMeter {
	return &RateMeter{span: time.Minute}
}

// Mark 记录一次完成。
func (m *RateMeter) Mark() {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.window = append(m.window, now)
	m.trim(now)
}

// Rates 返回 (每分钟, 每秒)。
func (m *RateMeter) Rates() (float64, float64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := time.Now()
	m.trim(now)
	if len(m.window) == 0 {
		return 0, 0
	}
	perMin := float64(len(m.window))
	// 若窗口内时间跨度不足一分钟，按实际跨度换算更贴近界面观感。
	span := now.Sub(m.window[0]).Seconds()
	if span < 1 {
		span = 1
	}
	perSec := perMin / span
	return perMin, perSec
}

func (m *RateMeter) trim(now time.Time) {
	cut := now.Add(-m.span)
	i := 0
	for i < len(m.window) && m.window[i].Before(cut) {
		i++
	}
	if i > 0 {
		m.window = append([]time.Time(nil), m.window[i:]...)
	}
}

// Limiter 是全局最小间隔限速器。
type Limiter struct {
	mu       sync.Mutex
	next     time.Time
	interval time.Duration
}

// NewLimiter 构造，interval<=0 表示不限速。
func NewLimiter(interval time.Duration) *Limiter {
	return &Limiter{interval: interval}
}

// Wait 阻塞到允许下一次发送。
func (l *Limiter) Wait(done <-chan struct{}) bool {
	if l == nil || l.interval <= 0 {
		return true
	}
	l.mu.Lock()
	now := time.Now()
	if l.next.Before(now) {
		l.next = now
	}
	at := l.next
	l.next = at.Add(l.interval)
	l.mu.Unlock()

	d := time.Until(at)
	if d <= 0 {
		return true
	}
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
		return true
	case <-done:
		return false
	}
}
