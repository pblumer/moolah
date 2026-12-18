-- One row describes this instance. The ID stays the same across restores.
CREATE TABLE instance (
  singleton  INTEGER PRIMARY KEY CHECK (singleton = 1),
  id         TEXT NOT NULL,
  created_at TEXT NOT NULL
) STRICT;

CREATE TABLE audit_event (
  id          TEXT PRIMARY KEY,
  occurred_at TEXT NOT NULL,
  actor_kind  TEXT NOT NULL CHECK (actor_kind IN ('system', 'person', 'agent')),
  actor_id    TEXT,
  action      TEXT NOT NULL,
  outcome     TEXT NOT NULL CHECK (outcome IN ('success', 'denied', 'failure')),
  CHECK (actor_kind = 'system' OR actor_id IS NOT NULL)
) STRICT, WITHOUT ROWID;

CREATE INDEX audit_event_time ON audit_event (occurred_at);

-- Guards against mistakes in the application, not against the owner of the file.
CREATE TRIGGER audit_event_no_update BEFORE UPDATE ON audit_event
BEGIN SELECT RAISE(ABORT, 'audit events cannot be changed'); END;

CREATE TRIGGER audit_event_no_delete BEFORE DELETE ON audit_event
BEGIN SELECT RAISE(ABORT, 'audit events cannot be deleted'); END;
