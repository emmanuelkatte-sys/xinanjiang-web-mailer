-- 0003 对齐原版模型
--
-- 1) 收件人级自定义变量：原版 Models.收件人 带 变量(Dictionary<string,string>)，
--    模板里 {变量名} 逐人替换。任务项需快照一份，保证投递时与导入时一致。
-- 2) 模板 HTML 语义：原版 邮件模板 是「正文 + HTML正文(bool)」，
--    即正文按 HTML 发送；这里用 html_as_body 表达同一语义。

ALTER TABLE recipients ADD COLUMN vars_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE task_items ADD COLUMN vars_json TEXT NOT NULL DEFAULT '{}';
ALTER TABLE templates  ADD COLUMN html_as_body INTEGER NOT NULL DEFAULT 0;
