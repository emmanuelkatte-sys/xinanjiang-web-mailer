//go:build windows

package monitor

import (
	"sync"
	"time"

	"golang.org/x/sys/windows"
)

var winState struct {
	mu       sync.Mutex
	lastCPU  time.Duration // 内核 + 用户态累计
	lastWall time.Time
}

// readCPUPercent 用 GetProcessTimes 差分算本进程 CPU 占用。
//
// 返回 -1 表示首次采样（无基线），上层保留上次值。
func readCPUPercent(prevAt time.Time) float64 {
	h, err := windows.GetCurrentProcess()
	if err != nil {
		return 0
	}
	var creation, exit, kernel, user windows.Filetime
	if err := windows.GetProcessTimes(h, &creation, &exit, &kernel, &user); err != nil {
		return 0
	}
	total := time.Duration(kernel.Nanoseconds()) + time.Duration(user.Nanoseconds())

	winState.mu.Lock()
	defer winState.mu.Unlock()
	now := time.Now()
	if winState.lastWall.IsZero() {
		winState.lastCPU = total
		winState.lastWall = now
		return 0
	}
	wall := now.Sub(winState.lastWall)
	if wall <= 0 {
		return 0
	}
	delta := total - winState.lastCPU
	winState.lastCPU = total
	winState.lastWall = now
	pct := float64(delta) / float64(wall) * 100
	if pct < 0 {
		return 0
	}
	if pct > 100*float64(NumCPU()) {
		pct = 100 * float64(NumCPU())
	}
	return pct
}
