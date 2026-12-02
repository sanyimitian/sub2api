CREATE INDEX CONCURRENTLY IF NOT EXISTS drawing_messages_user_seq_idx ON drawing_messages(user_id, seq DESC);
