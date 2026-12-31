-- 表、列、账号和来源地址均为示例，执行前请替换为实际名称。
-- 先由管理员创建专用只读账号。每张表仅授权需要查询的列。
GRANT SELECT (id, status, created_at)
  ON `example_db`.`orders` TO 'reader'@'localhost';

-- 核对该账号没有写权限、角色或授权选项。
SHOW GRANTS FOR 'reader'@'localhost';
