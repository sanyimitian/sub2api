-- Old rows (and inserts by pre-upgrade servers) have already credited the account.
-- New servers explicitly insert pending rows in the user's recharge transaction.
ALTER TABLE manual_recharge_records
    ADD COLUMN IF NOT EXISTS receipt_status TEXT NOT NULL DEFAULT 'legacy'
        CHECK (receipt_status IN ('legacy', 'pending', 'manual', 'auto')),
    ADD COLUMN IF NOT EXISTS operator_id BIGINT,
    ADD COLUMN IF NOT EXISTS confirmed_by BIGINT,
    ADD COLUMN IF NOT EXISTS confirmed_at TIMESTAMPTZ;

CREATE INDEX IF NOT EXISTS idx_manual_recharge_pending
    ON manual_recharge_records (created_at, id) WHERE receipt_status = 'pending';

-- A recipient accumulates receipts from many users. Keep the eight decimal
-- places and allow the sum to exceed the limit of one DECIMAL(20, 8) receipt.
ALTER TABLE manual_recharge_accounts ALTER COLUMN balance TYPE DECIMAL(40, 8);

CREATE TABLE IF NOT EXISTS manual_recharge_recipients (
    recipient VARCHAR(8) PRIMARY KEY CHECK (recipient IN ('鹏', '杰', '翔')),
    email TEXT CHECK (email <> '' AND email = lower(btrim(email))),
    email_hash BYTEA NOT NULL CHECK (octet_length(email_hash) = 32),
    updated_by BIGINT,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    CHECK (email IS NULL OR email_hash = sha256(convert_to('manual-recharge:' || email, 'UTF8'))),
    UNIQUE (email_hash) DEFERRABLE INITIALLY IMMEDIATE
);

-- Resolve defaults against local administrator accounts, including accounts
-- created after migration. Only explicitly edited bindings store an address.
INSERT INTO manual_recharge_recipients (recipient, email_hash) VALUES
    ('鹏', decode('2c33457ec47ca8d5f8ffd9f529c69445491b3096b71772823f8e44cd4273c850', 'hex')),
    ('翔', decode('7bd3a33b654ff4b4f7cc79141f0e84c394258e9388c19d8a8666ee64edc6f719', 'hex')),
    ('杰', decode('69934ae732bf455447b8efa99e8be74d8496339d978778e656bd63c6fde7dc2c', 'hex'))
ON CONFLICT (recipient) DO NOTHING;

CREATE TABLE IF NOT EXISTS manual_recharge_recipient_changes (
    id BIGSERIAL PRIMARY KEY,
    recipient VARCHAR(8) NOT NULL REFERENCES manual_recharge_recipients (recipient),
    previous_email TEXT NOT NULL,
    email TEXT NOT NULL,
    updated_by BIGINT NOT NULL,
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
