//go:build !windows && !linux

package monitor

import "time"

// readCPUPercent 在既非 Windows 也非 Linux 的平台暂不提供进程 CPU 采样（返回 0）。
func readCPUPercent(_ time.Time) float64 { return 0 }
