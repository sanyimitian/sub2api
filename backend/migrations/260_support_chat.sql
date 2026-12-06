-- One private conversation per user, shared by the site's administrators.
CREATE TABLE IF NOT EXISTS support_conversations (
    user_id BIGINT PRIMARY KEY REFERENCES users(id) ON DELETE CASCADE,
    last_message_id BIGINT NOT NULL DEFAULT 0,
    last_message_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    user_read_id BIGINT NOT NULL DEFAULT 0,
    admin_read_id BIGINT NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS support_conversations_recent_idx ON support_conversations(last_message_at DESC, user_id DESC);

-- Reservations are committed BEFORE creating files. No cascading deletion here:
-- cleanup must remove the physical file before releasing its quota, even after
-- a user is deleted or a process crashes in the middle of an upload.
CREATE TABLE IF NOT EXISTS support_images (
    id UUID PRIMARY KEY,
    user_id BIGINT NOT NULL,
    byte_size BIGINT NOT NULL CHECK (byte_size > 0 AND byte_size <= 5242880),
    content_type TEXT NOT NULL CHECK (content_type IN ('image/png','image/jpeg','image/webp')),
    ready BOOLEAN NOT NULL DEFAULT FALSE,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    expires_at TIMESTAMPTZ NOT NULL DEFAULT NOW() + INTERVAL '1 hour'
);
CREATE INDEX IF NOT EXISTS support_images_user_idx ON support_images(user_id);
CREATE INDEX IF NOT EXISTS support_images_expiry_idx ON support_images(expires_at);

CREATE TABLE IF NOT EXISTS support_messages (
    id BIGSERIAL PRIMARY KEY,
    user_id BIGINT NOT NULL REFERENCES support_conversations(user_id) ON DELETE CASCADE,
    sender_id BIGINT REFERENCES users(id) ON DELETE SET NULL,
    from_admin BOOLEAN NOT NULL,
    request_id UUID NOT NULL,
    fingerprint TEXT NOT NULL,
    text TEXT NOT NULL DEFAULT '' CHECK (char_length(text) <= 4000),
    has_image BOOLEAN NOT NULL DEFAULT FALSE,
    image_id UUID REFERENCES support_images(id) ON DELETE SET NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    UNIQUE(user_id, request_id),
    CHECK (text <> '' OR has_image)
);
CREATE INDEX IF NOT EXISTS support_messages_history_idx ON support_messages(user_id, id DESC);
CREATE INDEX IF NOT EXISTS support_messages_image_idx ON support_messages(image_id) WHERE image_id IS NOT NULL;
CREATE INDEX IF NOT EXISTS support_messages_unread_idx ON support_messages(user_id, from_admin, id);
