-- Agents act for the person who created them, with a token of their own and
-- grants for spaces that person owns (ADR-0015). Only the SHA-256 of a token
-- is stored. Agents are revoked, never deleted, so the audit log keeps its
-- references.
CREATE TABLE agent (
  id           TEXT PRIMARY KEY,
  person_id    TEXT NOT NULL REFERENCES person (id),
  name         TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
  token_hash   BLOB NOT NULL UNIQUE CHECK (length(token_hash) = 32),
  expires_at   TEXT NOT NULL,
  revoked_at   TEXT,
  last_used_at TEXT,
  version      INTEGER NOT NULL DEFAULT 1,
  created_at   TEXT NOT NULL
) STRICT, WITHOUT ROWID;

CREATE INDEX agent_person ON agent (person_id);

CREATE TABLE agent_grant (
  agent_id  TEXT NOT NULL REFERENCES agent (id),
  space_id  TEXT NOT NULL REFERENCES space (id),
  level     TEXT NOT NULL CHECK (level IN ('read', 'propose', 'book')),
  -- The limits of booking: the largest amount of one transaction, in the
  -- currency of the space, and how many a day.
  max_minor INTEGER CHECK (max_minor > 0),
  currency  TEXT CHECK (length(currency) = 3),
  scale     INTEGER CHECK (scale BETWEEN 0 AND 4),
  per_day   INTEGER CHECK (per_day BETWEEN 1 AND 1000),
  CHECK ((level = 'book') = (max_minor IS NOT NULL AND currency IS NOT NULL AND scale IS NOT NULL AND per_day IS NOT NULL)),
  CHECK (level = 'book' OR (max_minor IS NULL AND currency IS NULL AND scale IS NULL AND per_day IS NULL)),
  PRIMARY KEY (agent_id, space_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX agent_grant_space ON agent_grant (space_id);

-- Accounts and categories an agent may book on.
CREATE TABLE agent_grant_account (
  agent_id   TEXT NOT NULL,
  space_id   TEXT NOT NULL,
  account_id TEXT NOT NULL REFERENCES account (id),
  PRIMARY KEY (agent_id, space_id, account_id),
  FOREIGN KEY (agent_id, space_id) REFERENCES agent_grant (agent_id, space_id)
) STRICT, WITHOUT ROWID;

CREATE TRIGGER agent_fixed BEFORE UPDATE OF id, person_id, created_at ON agent
BEGIN SELECT RAISE(ABORT, 'an agent cannot move'); END;

CREATE TRIGGER agent_revoked BEFORE UPDATE ON agent WHEN OLD.revoked_at IS NOT NULL
BEGIN SELECT RAISE(ABORT, 'a revoked agent cannot change'); END;

CREATE TRIGGER agent_no_delete BEFORE DELETE ON agent
BEGIN SELECT RAISE(ABORT, 'agents are revoked, not deleted'); END;

CREATE TRIGGER agent_grant_owner BEFORE INSERT ON agent_grant
WHEN NOT EXISTS (SELECT 1 FROM agent a JOIN membership m ON m.person_id = a.person_id
  WHERE a.id = NEW.agent_id AND m.space_id = NEW.space_id AND m.role = 'owner')
BEGIN SELECT RAISE(ABORT, 'an agent can only get a grant for a space its person owns'); END;

CREATE TRIGGER agent_grant_fixed BEFORE UPDATE ON agent_grant
BEGIN SELECT RAISE(ABORT, 'grants are replaced, not changed'); END;

CREATE TRIGGER agent_grant_account_space BEFORE INSERT ON agent_grant_account
WHEN NOT EXISTS (SELECT 1 FROM account WHERE id = NEW.account_id AND space_id = NEW.space_id)
BEGIN SELECT RAISE(ABORT, 'the account belongs to another space'); END;
