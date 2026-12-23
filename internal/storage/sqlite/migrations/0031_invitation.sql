-- Invitations into shared spaces (ADR-0017). Only the SHA-256 of the token is
-- stored. An invitation ends once: somebody joined, or it was withdrawn. The
-- rows stay, so the audit log keeps its references.
CREATE TABLE invitation (
  id         TEXT PRIMARY KEY,
  space_id   TEXT NOT NULL REFERENCES space (id),
  role       TEXT NOT NULL CHECK (role IN ('owner', 'editor', 'reviewer', 'viewer')),
  token_hash BLOB NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  invited_by TEXT NOT NULL REFERENCES person (id),
  created_at TEXT NOT NULL,
  expires_at TEXT NOT NULL CHECK (expires_at > created_at),
  ended_at   TEXT,
  joined_by  TEXT REFERENCES person (id),
  CHECK (joined_by IS NULL OR ended_at IS NOT NULL)
) STRICT, WITHOUT ROWID;

CREATE INDEX invitation_open ON invitation (space_id, invited_by) WHERE ended_at IS NULL;

CREATE TRIGGER invitation_insert BEFORE INSERT ON invitation
WHEN NEW.ended_at IS NOT NULL OR NOT EXISTS (SELECT 1 FROM space s JOIN membership m ON m.space_id = s.id
  WHERE s.id = NEW.space_id AND s.kind = 'shared' AND m.person_id = NEW.invited_by AND m.role = 'owner')
BEGIN SELECT RAISE(ABORT, 'only an owner invites, into a shared space'); END;

CREATE TRIGGER invitation_fixed BEFORE UPDATE ON invitation
WHEN OLD.ended_at IS NOT NULL
  OR NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id OR NEW.role IS NOT OLD.role
  OR NEW.token_hash IS NOT OLD.token_hash OR NEW.invited_by IS NOT OLD.invited_by
  OR NEW.created_at IS NOT OLD.created_at OR NEW.expires_at IS NOT OLD.expires_at
BEGIN SELECT RAISE(ABORT, 'an invitation only ends, once'); END;

CREATE TRIGGER invitation_no_delete BEFORE DELETE ON invitation
BEGIN SELECT RAISE(ABORT, 'invitations are not deleted'); END;

-- Until now nobody could leave a space.
CREATE TRIGGER membership_last_owner BEFORE UPDATE OF role ON membership
WHEN OLD.role = 'owner' AND NEW.role <> 'owner'
  AND NOT EXISTS (SELECT 1 FROM membership WHERE space_id = OLD.space_id AND person_id <> OLD.person_id AND role = 'owner')
BEGIN SELECT RAISE(ABORT, 'a space has an owner'); END;

CREATE TRIGGER membership_last_owner_leaves BEFORE DELETE ON membership
WHEN OLD.role = 'owner'
  AND NOT EXISTS (SELECT 1 FROM membership WHERE space_id = OLD.space_id AND person_id <> OLD.person_id AND role = 'owner')
BEGIN SELECT RAISE(ABORT, 'a space has an owner'); END;
