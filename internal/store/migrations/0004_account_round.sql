-- 0004 账户「本轮」语义
--
-- 原版 SMTP账户 有「本轮停用 / 重置本轮」：失败达阈值只在本轮停用，
-- 下一轮（新任务）开始时重置，不会因为历史失败永久拖累账户。
-- 这里用 round_disabled 区分「本轮自动停用」与「手动停用」。

ALTER TABLE smtp_accounts ADD COLUMN round_disabled INTEGER NOT NULL DEFAULT 0;
ALTER TABLE smtp_accounts ADD COLUMN round_sent     INTEGER NOT NULL DEFAULT 0;
