-- Named lists of changes to the forecast. Only the changes are kept; nothing
-- here changes the ledger, a budget or a recurring payment.
CREATE TABLE scenario (
  id         TEXT PRIMARY KEY,
  space_id   TEXT NOT NULL REFERENCES space (id),
  name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
  changes    TEXT NOT NULL CHECK (json_valid(changes) AND json_type(changes) = 'array' AND length(changes) <= 65536),
  version    INTEGER NOT NULL DEFAULT 1,
  changed_by TEXT NOT NULL REFERENCES person (id),
  changed_at TEXT NOT NULL
) STRICT, WITHOUT ROWID;

CREATE INDEX scenario_space ON scenario (space_id, name);
