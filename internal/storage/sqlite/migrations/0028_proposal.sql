-- Proposals of agents that a person approves or refuses (ADR-0015, M5.5).
-- A proposal keeps the exact command: its kind, the normalized input and the
-- hash of the operation it books with once approved. Only the decision is
-- ever written afterwards; proposals are never deleted, so the audit log
-- keeps its references. Whether it was booked is in the operation table.
CREATE TABLE proposal (
  id           TEXT PRIMARY KEY,
  space_id     TEXT NOT NULL REFERENCES space (id),
  agent_id     TEXT NOT NULL REFERENCES agent (id),
  operation_id TEXT NOT NULL,
  kind         TEXT NOT NULL CHECK (kind IN ('transaction.record', 'inbox.categorize', 'transaction.delete')),
  input        TEXT NOT NULL CHECK (json_valid(input) AND length(input) <= 262144),
  content_hash BLOB NOT NULL CHECK (length(content_hash) = 32),
  reasons      TEXT NOT NULL CHECK (json_valid(reasons) AND json_type(reasons) = 'array'),
  why          TEXT NOT NULL CHECK (length(why) <= 500),
  created_at   TEXT NOT NULL,
  expires_at   TEXT NOT NULL CHECK (expires_at > created_at),
  decision     TEXT CHECK (decision IN ('approved', 'refused')),
  decided_by   TEXT REFERENCES person (id),
  decided_at   TEXT,
  CHECK ((decision IS NULL) = (decided_by IS NULL) AND (decision IS NULL) = (decided_at IS NULL)),
  UNIQUE (space_id, operation_id)
) STRICT;

CREATE INDEX proposal_open ON proposal (space_id, decision, expires_at);

CREATE TRIGGER proposal_fixed BEFORE UPDATE ON proposal
WHEN OLD.decision IS NOT NULL
  OR NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id OR NEW.agent_id IS NOT OLD.agent_id
  OR NEW.operation_id IS NOT OLD.operation_id OR NEW.kind IS NOT OLD.kind OR NEW.input IS NOT OLD.input
  OR NEW.content_hash IS NOT OLD.content_hash OR NEW.reasons IS NOT OLD.reasons OR NEW.why IS NOT OLD.why
  OR NEW.created_at IS NOT OLD.created_at OR NEW.expires_at IS NOT OLD.expires_at
BEGIN SELECT RAISE(ABORT, 'a proposal is only decided, once'); END;

CREATE TRIGGER proposal_no_delete BEFORE DELETE ON proposal
BEGIN SELECT RAISE(ABORT, 'proposals are not deleted'); END;

-- The agent of an operation, so that it can ask what became of it.
CREATE TABLE agent_operation (
  space_id     TEXT NOT NULL,
  operation_id TEXT NOT NULL,
  agent_id     TEXT NOT NULL REFERENCES agent (id),
  PRIMARY KEY (space_id, operation_id),
  FOREIGN KEY (space_id, operation_id) REFERENCES operation (space_id, id)
) STRICT, WITHOUT ROWID;
