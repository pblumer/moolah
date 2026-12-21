-- Transactions and due days that a person looked at and found fine, for one
-- reason. Nothing here changes a transaction.
CREATE TABLE unusual_fine (
  space_id   TEXT NOT NULL REFERENCES space (id),
  kind       TEXT NOT NULL CHECK (kind IN ('high', 'new', 'duplicate', 'changed', 'missing')),
  subject    TEXT NOT NULL CHECK (length(subject) BETWEEN 1 AND 100),
  changed_by TEXT NOT NULL REFERENCES person (id),
  changed_at TEXT NOT NULL,
  PRIMARY KEY (space_id, kind, subject)
) STRICT, WITHOUT ROWID;
