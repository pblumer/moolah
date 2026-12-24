-- The pages that show the audit trail read it by space, newest first.
CREATE INDEX audit_event_space ON audit_event (space_id, occurred_at);

-- For how many months after booking a kept statement file stays; 0 until
-- somebody deletes it. This is for all files of the space, also when it no
-- longer keeps new ones.
ALTER TABLE space ADD COLUMN keep_months INTEGER NOT NULL DEFAULT 0 CHECK (keep_months IN (0, 3, 12, 24));
