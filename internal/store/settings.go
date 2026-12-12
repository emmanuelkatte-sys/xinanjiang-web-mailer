package store

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"strings"

	"github.com/emmanuelkatte-sys/xinanjiang-web-mailer/internal/config"
)

// GetSettings 读取某用户的设置；无记录时返回默认值。
func (d *DB) GetSettings(ctx context.Context, userID int64) (config.Settings, error) {
	def := config.Default()
	var (
		s            config.Settings
		emailFixed   int
		btEnabled    int
		proxyEnabled int
		heloEnabled  int
		dkim         int
		dkimWild     int
		perturb      int
		certPerConn  int
		updated      int64
	)
	err := d.sql.QueryRowContext(ctx, `
		SELECT concurrency, per_account_concurrency, interval_ms, retries, connect_timeout_s, fail_threshold,
		       sender_name, sender_user, sender_email_fixed, sender_email,
		       backtest_enabled, backtest_every, backtest_email, mode,
		       fast_proxy_enabled, fast_proxy, fast_rotate_every, fast_dns,
		       fast_helo, fast_helo_mode, fast_helo_value, fast_helo_file, fast_helo_suffix,
		       fast_tls, fast_dkim, fast_dkim_wildcard, header_disable_mask,
		       html_perturb, utls_profile, cert_per_conn, updated_at
		FROM settings WHERE user_id = ?`, userID).Scan(
		&s.Concurrency, &s.PerAccountConcurrency, &s.IntervalMS, &s.Retries, &s.ConnectTimeout, &s.FailThreshold,
		&s.SenderName, &s.SenderUser, &emailFixed, &s.SenderEmail,
		&btEnabled, &s.BacktestEvery, &s.BacktestEmail, &s.Mode,
		&proxyEnabled, &s.FastProxy, &s.FastRotateEvery, &s.FastDNS,
		&heloEnabled, &s.FastHELOMode, &s.FastHELOValue, &s.FastHELOFile, &s.FastHELOSuffix,
		&s.FastTLS, &dkim, &dkimWild, &s.HeaderDisableMask,
		&perturb, &s.UTLSProfile, &certPerConn, &updated,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return def, nil
	}
	if err != nil {
		return def, err
	}
	s.SenderEmailFixed = Bool(emailFixed)
	s.BacktestEnabled = Bool(btEnabled)
	s.FastProxyEnabled = Bool(proxyEnabled)
	s.FastHELO = Bool(heloEnabled)
	s.FastDKIM = Bool(dkim)
	s.FastDKIMWildcard = Bool(dkimWild)
	s.HTMLPerturb = Bool(perturb)
	s.CertPerConn = Bool(certPerConn)
	// 这三项原版没有设置项，固定为原版语义（见 config.ApplyOriginalDefaults）
	s.ApplyOriginalDefaults()
	return s, nil
}

// SaveSettings 覆盖写入某用户的设置。
func (d *DB) SaveSettings(ctx context.Context, userID int64, s config.Settings) error {
	// 强制原版语义：HTML 扰动恒开、指纹随机、不使用每连接证书
	s.ApplyOriginalDefaults()
	const cols = 32 // user_id + 30 项设置 + updated_at
	placeholders := strings.TrimSuffix(strings.Repeat("?,", cols), ",")
	query := fmt.Sprintf(`
		INSERT INTO settings(
			user_id, concurrency, per_account_concurrency, interval_ms, retries, connect_timeout_s, fail_threshold,
			sender_name, sender_user, sender_email_fixed, sender_email,
			backtest_enabled, backtest_every, backtest_email, mode,
			fast_proxy_enabled, fast_proxy, fast_rotate_every, fast_dns,
			fast_helo, fast_helo_mode, fast_helo_value, fast_helo_file, fast_helo_suffix,
			fast_tls, fast_dkim, fast_dkim_wildcard, header_disable_mask,
			html_perturb, utls_profile, cert_per_conn, updated_at
		) VALUES(%s)
		ON CONFLICT(user_id) DO UPDATE SET
			concurrency=excluded.concurrency,
			per_account_concurrency=excluded.per_account_concurrency,
			interval_ms=excluded.interval_ms,
			retries=excluded.retries,
			connect_timeout_s=excluded.connect_timeout_s,
			fail_threshold=excluded.fail_threshold,
			sender_name=excluded.sender_name,
			sender_user=excluded.sender_user,
			sender_email_fixed=excluded.sender_email_fixed,
			sender_email=excluded.sender_email,
			backtest_enabled=excluded.backtest_enabled,
			backtest_every=excluded.backtest_every,
			backtest_email=excluded.backtest_email,
			mode=excluded.mode,
			fast_proxy_enabled=excluded.fast_proxy_enabled,
			fast_proxy=excluded.fast_proxy,
			fast_rotate_every=excluded.fast_rotate_every,
			fast_dns=excluded.fast_dns,
			fast_helo=excluded.fast_helo,
			fast_helo_mode=excluded.fast_helo_mode,
			fast_helo_value=excluded.fast_helo_value,
			fast_helo_file=excluded.fast_helo_file,
			fast_helo_suffix=excluded.fast_helo_suffix,
			fast_tls=excluded.fast_tls,
			fast_dkim=excluded.fast_dkim,
			fast_dkim_wildcard=excluded.fast_dkim_wildcard,
			header_disable_mask=excluded.header_disable_mask,
			html_perturb=excluded.html_perturb,
			utls_profile=excluded.utls_profile,
			cert_per_conn=excluded.cert_per_conn,
			updated_at=excluded.updated_at`, placeholders)

	_, err := d.sql.ExecContext(ctx, query,
		userID, s.Concurrency, s.PerAccountConcurrency, s.IntervalMS, s.Retries, s.ConnectTimeout, s.FailThreshold,
		s.SenderName, s.SenderUser, Int(s.SenderEmailFixed), s.SenderEmail,
		Int(s.BacktestEnabled), s.BacktestEvery, s.BacktestEmail, s.Mode,
		Int(s.FastProxyEnabled), s.FastProxy, s.FastRotateEvery, s.FastDNS,
		Int(s.FastHELO), s.FastHELOMode, s.FastHELOValue, s.FastHELOFile, s.FastHELOSuffix,
		s.FastTLS, Int(s.FastDKIM), Int(s.FastDKIMWildcard), s.HeaderDisableMask,
		Int(s.HTMLPerturb), s.UTLSProfile, Int(s.CertPerConn), d.Now().Unix(),
	)
	return err
}
