package store

import (
	"context"
	"time"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// ResetRunningTasks 在进程启动时把残留的「运行中」任务标记为已停止。
//
// 工业级部署里进程会被 systemd 重启、被 kubectl 驱逐、被 OOM 杀掉；
// 内存中的调度器随之消失，但数据库里任务仍是「运行中」，界面会永远转圈。
// 启动时纠偏一次，让状态与真实一致（用户可手动继续）。
func (d *DB) ResetRunningTasks(ctx context.Context) (int64, error) {
	res, err := d.sql.ExecContext(ctx, `
		UPDATE tasks
		SET state = ?, last_error = ?, ended_at = COALESCE(ended_at, ?)
		WHERE state = ?`,
		config.TaskStopped, "进程重启，任务已中断（可在界面点「继续」恢复）",
		time.Now().Unix(), config.TaskRunning)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// ResetSendingItems 把卡在「发送中」的明细退回「待发」。
func (d *DB) ResetSendingItems(ctx context.Context) (int64, error) {
	res, err := d.sql.ExecContext(ctx, `
		UPDATE task_items SET state = ?, updated_at = ?
		WHERE state = ?`,
		config.StatePending, time.Now().Unix(), config.StateSending)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	return n, nil
}

// Ping 检查数据库可用（就绪探针用）。
func (d *DB) Ping(ctx context.Context) error {
	return d.sql.PingContext(ctx)
}

// Metrics 是可导出的运行指标快照。
type Metrics struct {
	TasksByState   map[string]int64
	ItemsByState   map[string]int64
	Accounts       int64
	AccountsActive int64
	Users          int64
	QueueDepth     int64 // 待发明细总数
}

// MetricsSnapshot 聚合指标（供 /metrics 使用，单次查询、避免逐任务扫描）。
func (d *DB) MetricsSnapshot(ctx context.Context) (Metrics, error) {
	m := Metrics{TasksByState: map[string]int64{}, ItemsByState: map[string]int64{}}

	rows, err := d.sql.QueryContext(ctx, `SELECT state, COUNT(*) FROM tasks GROUP BY state`)
	if err != nil {
		return m, err
	}
	for rows.Next() {
		var s string
		var n int64
		if err := rows.Scan(&s, &n); err != nil {
			rows.Close()
			return m, err
		}
		m.TasksByState[s] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return m, err
	}

	rows, err = d.sql.QueryContext(ctx, `SELECT state, COUNT(*) FROM task_items GROUP BY state`)
	if err != nil {
		return m, err
	}
	for rows.Next() {
		var s string
		var n int64
		if err := rows.Scan(&s, &n); err != nil {
			rows.Close()
			return m, err
		}
		m.ItemsByState[s] = n
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return m, err
	}
	m.QueueDepth = m.ItemsByState[config.StatePending]

	if err := d.sql.QueryRowContext(ctx, `
		SELECT COUNT(*), COALESCE(SUM(CASE WHEN enabled = 1 THEN 1 ELSE 0 END), 0)
		FROM smtp_accounts`).Scan(&m.Accounts, &m.AccountsActive); err != nil {
		return m, err
	}
	if err := d.sql.QueryRowContext(ctx, `SELECT COUNT(*) FROM users`).Scan(&m.Users); err != nil {
		return m, err
	}
	return m, nil
}
