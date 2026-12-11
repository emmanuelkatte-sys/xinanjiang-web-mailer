//go:build !windows

package monitor

import "time"

// readCPUPercent 在非 Windows 平台暂不提供进程 CPU 采样（返回 0）。
func readCPUPercent(_ time.Time) float64 { return 0 }
