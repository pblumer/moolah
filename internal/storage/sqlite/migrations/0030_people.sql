-- One person looks after the instance (ADR-0017). This gives no access to any
-- space. Until now everybody could change the defaults, so it becomes the
-- person who was created first.
CREATE TABLE administrator (
  singleton INTEGER PRIMARY KEY CHECK (singleton = 1),
  person_id TEXT NOT NULL REFERENCES person (id)
) STRICT;

INSERT INTO administrator (singleton, person_id)
  SELECT 1, id FROM person ORDER BY created_at, id LIMIT 1;

-- What the administrator sees and sets. A person without a row never signed in
-- and is not blocked.
CREATE TABLE person_state (
  person_id    TEXT PRIMARY KEY REFERENCES person (id),
  signed_in_at TEXT,
  blocked_at   TEXT
) STRICT, WITHOUT ROWID;

INSERT INTO person_state (person_id, signed_in_at)
  SELECT p.id, max(e.occurred_at) FROM person p JOIN audit_event e ON e.actor_id = p.id
  WHERE e.actor_kind = 'person' AND e.outcome = 'success' AND e.action IN ('person.owner_created', 'session.created')
  GROUP BY p.id;

CREATE TRIGGER administrator_no_delete BEFORE DELETE ON administrator
BEGIN SELECT RAISE(ABORT, 'an instance has an administrator'); END;

CREATE TRIGGER administrator_not_blocked BEFORE UPDATE ON administrator
WHEN EXISTS (SELECT 1 FROM person_state WHERE person_id = NEW.person_id AND blocked_at IS NOT NULL)
BEGIN SELECT RAISE(ABORT, 'a blocked person cannot be the administrator'); END;

CREATE TRIGGER person_state_block BEFORE UPDATE OF blocked_at ON person_state
WHEN NEW.blocked_at IS NOT NULL AND EXISTS (SELECT 1 FROM administrator WHERE person_id = NEW.person_id)
BEGIN SELECT RAISE(ABORT, 'the administrator cannot be blocked'); END;

CREATE TRIGGER person_state_block_new BEFORE INSERT ON person_state
WHEN NEW.blocked_at IS NOT NULL AND EXISTS (SELECT 1 FROM administrator WHERE person_id = NEW.person_id)
BEGIN SELECT RAISE(ABORT, 'the administrator cannot be blocked'); END;

-- The ID names a session on the page; the token hash never leaves the program.
ALTER TABLE session ADD COLUMN id TEXT NOT NULL DEFAULT '';
ALTER TABLE session ADD COLUMN device TEXT NOT NULL DEFAULT '' CHECK (length(device) <= 40);
UPDATE session SET id = lower(hex(randomblob(16)));
CREATE UNIQUE INDEX session_id ON session (id);

-- For requests that were already running when the person was blocked.
CREATE TRIGGER session_blocked BEFORE INSERT ON session
WHEN EXISTS (SELECT 1 FROM person_state WHERE person_id = NEW.person_id AND blocked_at IS NOT NULL)
BEGIN SELECT RAISE(ABORT, 'a blocked person cannot sign in'); END;

CREATE TRIGGER agent_blocked BEFORE INSERT ON agent
WHEN EXISTS (SELECT 1 FROM person_state WHERE person_id = NEW.person_id AND blocked_at IS NOT NULL)
BEGIN SELECT RAISE(ABORT, 'a blocked person cannot have a new agent'); END;
