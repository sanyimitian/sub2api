-- 仅更正客服三的旧 QQ，保留其他联系方式和管理员已修改的号码。
UPDATE settings
SET value = regexp_replace(
        value,
        '(^[ \t]*客服三[ \t]*[Qq]{2}[ \t]*[：:][ \t]*)652794549(?![0-9])',
        '\1' || '3652794549', 'gn'
    ),
    updated_at = NOW()
WHERE key = 'contact_info'
  AND value ~ '(?n)^[ \t]*客服三[ \t]*[Qq]{2}[ \t]*[：:][ \t]*652794549(?![0-9])';
