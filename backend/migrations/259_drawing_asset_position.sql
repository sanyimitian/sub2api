-- NOW() is constant within a transaction. Preserve reference/output order
-- explicitly instead of letting random asset IDs break timestamp ties.
-- Historical rows retain their existing order because the upload order was not stored.
ALTER TABLE drawing_assets ADD COLUMN IF NOT EXISTS position INTEGER NOT NULL DEFAULT 0;
