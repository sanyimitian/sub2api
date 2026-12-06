-- Bind unfinished uploads to their exact payload so retries reuse one reservation.
ALTER TABLE support_images ADD COLUMN IF NOT EXISTS fingerprint TEXT NOT NULL DEFAULT '';
UPDATE support_images a SET fingerprint=m.fingerprint
FROM support_messages m WHERE m.image_id=a.id AND a.fingerprint='';
-- Old unfinished reservations have no payload identity; retain their accounting
-- until the janitor removes their files, but make them eligible immediately.
UPDATE support_images SET expires_at=LEAST(expires_at,NOW()) WHERE NOT ready AND fingerprint='';
