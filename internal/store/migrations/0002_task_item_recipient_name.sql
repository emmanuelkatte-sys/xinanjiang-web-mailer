-- 0002 收件人姓名进入任务项
--
-- 背景：导入时已保存 recipients.name，但 task_items 只存了邮箱，
-- 导致模板变量 {to_name} 恒为空。这里把姓名随任务一起快照，
-- 保证投递时的变量上下文与导入时一致（不随后续改列表而漂移）。

ALTER TABLE task_items ADD COLUMN rcpt_name TEXT NOT NULL DEFAULT '';
