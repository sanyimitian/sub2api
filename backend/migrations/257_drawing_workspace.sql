CREATE TABLE IF NOT EXISTS drawing_conversations (
    id UUID PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    title VARCHAR(120) NOT NULL DEFAULT '新对话',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS drawing_conversations_user_idx ON drawing_conversations(user_id, updated_at DESC);

CREATE TABLE IF NOT EXISTS drawing_messages (
    id UUID PRIMARY KEY,
    seq BIGSERIAL UNIQUE,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    conversation_id UUID NOT NULL REFERENCES drawing_conversations(id) ON DELETE CASCADE,
    request JSONB NOT NULL,
    model TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('processing', 'completed', 'failed')),
    error TEXT NOT NULL DEFAULT '',
    reserved_bytes BIGINT NOT NULL DEFAULT 0 CHECK (reserved_bytes >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '35 minutes'
);
CREATE INDEX IF NOT EXISTS drawing_messages_conversation_idx ON drawing_messages(user_id, conversation_id, seq DESC);
CREATE INDEX IF NOT EXISTS drawing_messages_pending_idx ON drawing_messages(user_id) WHERE status = 'processing';

CREATE TABLE IF NOT EXISTS drawing_assets (
    id UUID PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    message_id UUID REFERENCES drawing_messages(id) ON DELETE SET NULL,
    kind TEXT NOT NULL CHECK (kind IN ('generated', 'reference')),
    content_type TEXT NOT NULL,
    byte_size BIGINT NOT NULL CHECK (byte_size > 0),
    width INTEGER NOT NULL,
    height INTEGER NOT NULL,
    prompt TEXT NOT NULL DEFAULT '',
    model TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS drawing_assets_user_idx ON drawing_assets(user_id, created_at DESC);
CREATE INDEX IF NOT EXISTS drawing_assets_message_idx ON drawing_assets(message_id);

-- Deletion is durable: database rollback never removes a file. Queued files
-- continue counting against the quota until physical removal succeeds.
CREATE TABLE IF NOT EXISTS drawing_file_deletions (
    id UUID PRIMARY KEY,
    user_id BIGINT NOT NULL,
    byte_size BIGINT NOT NULL,
    queued_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);
CREATE INDEX IF NOT EXISTS drawing_file_deletions_user_idx ON drawing_file_deletions(user_id);
CREATE OR REPLACE FUNCTION enqueue_drawing_file_deletion() RETURNS TRIGGER AS $$
BEGIN
    INSERT INTO drawing_file_deletions(id,user_id,byte_size) VALUES(OLD.id,OLD.user_id,OLD.byte_size) ON CONFLICT(id) DO NOTHING;
    RETURN OLD;
END;
$$ LANGUAGE plpgsql;
DROP TRIGGER IF EXISTS drawing_asset_delete_queue ON drawing_assets;
CREATE TRIGGER drawing_asset_delete_queue BEFORE DELETE ON drawing_assets FOR EACH ROW EXECUTE FUNCTION enqueue_drawing_file_deletion();
