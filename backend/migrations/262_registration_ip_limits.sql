-- 每次成功自助注册占一个名额。普通删号不返还名额，OAuth 注册补偿按用户 ID 返还。
CREATE TABLE IF NOT EXISTS registration_ip_limits (
    ip_hash TEXT NOT NULL,
    registered_on DATE NOT NULL,
    user_id BIGINT PRIMARY KEY
);
CREATE INDEX IF NOT EXISTS idx_registration_ip_limits_ip_day
    ON registration_ip_limits (ip_hash, registered_on);

-- 当天已成功的邮箱注册也计入。历史日志用负数 ID，避免与新注册用户的正数 ID 冲突。
-- 与应用一样规范化 IPv6，并将 IPv4 映射地址按 IPv4 计数。忽略无法解析的旧记录。
DO $$
DECLARE
    entry RECORD;
    addr INET;
BEGIN
    FOR entry IN
        SELECT id, client_ip FROM audit_logs
        WHERE created_at >= CURRENT_DATE AND created_at < CURRENT_DATE + 1
          AND action = 'auth.register' AND status_code = 200 AND client_ip <> ''
    LOOP
        BEGIN
            addr := split_part(btrim(entry.client_ip), '%', 1)::inet;
        EXCEPTION WHEN invalid_text_representation THEN
            CONTINUE;
        END;
        IF addr <<= '::ffff:0:0/96'::inet THEN
            addr := '0.0.0.0'::inet + (addr - '::ffff:0:0'::inet);
        END IF;
        INSERT INTO registration_ip_limits (ip_hash, registered_on, user_id)
        VALUES (encode(sha256(convert_to(host(addr), 'UTF8')), 'hex'), CURRENT_DATE, -entry.id)
        ON CONFLICT (user_id) DO NOTHING;
    END LOOP;
END $$;
