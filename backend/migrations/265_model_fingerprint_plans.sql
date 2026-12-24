CREATE TABLE IF NOT EXISTS model_fingerprint_plans (
    id BIGSERIAL PRIMARY KEY,
    account_id BIGINT NOT NULL REFERENCES accounts(id) ON DELETE CASCADE,
    model VARCHAR(200) NOT NULL,
    expected VARCHAR(200) NOT NULL,
    cron_expression VARCHAR(100) NOT NULL,
    enabled BOOLEAN NOT NULL,
    next_run_at TIMESTAMPTZ,
    last_run_at TIMESTAMPTZ,
    last_status VARCHAR(20) NOT NULL DEFAULT '',
    run_id UUID,
    running_until TIMESTAMPTZ,
    UNIQUE (account_id, model)
);

CREATE INDEX IF NOT EXISTS idx_model_fingerprint_plans_due
    ON model_fingerprint_plans (next_run_at, id) WHERE enabled;
