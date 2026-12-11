//go:build linux

package monitor

import (
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
)

// linuxState 保存上一次采样的累计 CPU 时间与墙钟，用于差分。
var linuxState struct {
	mu       sync.Mutex
	lastSec  float64
	lastWall time.Time
}

// userHZ 是 /proc 里 utime/stime 的单位（Linux 默认 USER_HZ=100）。
const userHZ = 100.0

// readCPUPercent 读 /proc/self/stat 的 utime+stime 做差分，得到本进程 CPU 占用。
//
// stat 第 14/15 字段是 utime/stime（单位 tick）；comm 字段可能含空格与括号，
// 因此从最后一个 ')' 之后开始切分。
func readCPUPercent(_ time.Time) float64 {
	b, err := os.ReadFile("/proc/self/stat")
	if err != nil {
		return 0
	}
	s := string(b)
	i := strings.LastIndexByte(s, ')')
	if i < 0 || i+2 >= len(s) {
		return 0
	}
	fields := strings.Fields(s[i+2:])
	// fields[0]=state(第3字段)，utime 是第14字段 → index 11，stime 第15 → index 12
	if len(fields) < 13 {
		return 0
	}
	ut, err1 := strconv.ParseInt(fields[11], 10, 64)
	st, err2 := strconv.ParseInt(fields[12], 10, 64)
	if err1 != nil || err2 != nil {
		return 0
	}
	cpuSec := float64(ut+st) / userHZ

	linuxState.mu.Lock()
	defer linuxState.mu.Unlock()
	now := time.Now()
	if linuxState.lastWall.IsZero() {
		linuxState.lastSec = cpuSec
		linuxState.lastWall = now
		return 0
	}
	wall := now.Sub(linuxState.lastWall).Seconds()
	if wall <= 0 {
		return 0
	}
	delta := cpuSec - linuxState.lastSec
	linuxState.lastSec = cpuSec
	linuxState.lastWall = now
	pct := delta / wall * 100
	if pct < 0 {
		return 0
	}
	if pct > 100*float64(NumCPU()) {
		pct = 100 * float64(NumCPU())
	}
	return pct
}
