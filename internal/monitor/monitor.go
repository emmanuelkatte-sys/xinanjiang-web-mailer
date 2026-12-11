// Package monitor 提供进程级运行指标（CPU% 与内存 MB），对应原版 Monitor.性能监控。
//
// 内存取 Go 运行时 Sys（进程向 OS 申请的总量，跨平台可用）；
// CPU 百分比在 Windows 上通过 GetProcessTimes 差分计算，其他平台返回 0。
package monitor

import (
	"runtime"
	"sync"
	"time"
)

// Sample 是一次采样的结果。
type Sample struct {
	CPUPercent float64 `json:"cpu_percent"`
	MemMB      float64 `json:"mem_mb"`
	At         int64   `json:"at"`
}

var (
	mu     sync.Mutex
	lastAt time.Time
	cpuAt  time.Time
	cpuVal float64
	start  = time.Now()
)

// Read 返回当前采样（CPU 用滑动差分，内存用运行时统计）。
func Read() Sample {
	var ms runtime.MemStats
	runtime.ReadMemStats(&ms)

	mu.Lock()
	defer mu.Unlock()
	now := time.Now()
	// CPU 采样节流到 1 秒，避免频繁调用 OS。
	if lastAt.IsZero() || now.Sub(lastAt) >= time.Second {
		cpuVal = readCPUPercent(cpuAt)
		cpuAt = now
		lastAt = now
	}
	return Sample{
		CPUPercent: round1(cpuVal),
		MemMB:      round1(float64(ms.Sys) / (1024 * 1024)),
		At:         now.Unix(),
	}
}

// UptimeSeconds 返回进程运行时长。
func UptimeSeconds() int64 {
	return int64(time.Since(start).Seconds())
}

// NumCPU 返回逻辑核数（CPU% 上限参考）。
func NumCPU() int { return runtime.NumCPU() }

func round1(v float64) float64 {
	if v < 0 {
		return 0
	}
	return float64(int(v*10+0.5)) / 10
}
