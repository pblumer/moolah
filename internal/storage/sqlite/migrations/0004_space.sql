-- All finance records belong to exactly one space. The kind never changes.
CREATE TABLE space (
  id                      TEXT PRIMARY KEY,
  kind                    TEXT NOT NULL CHECK (kind IN ('private', 'shared')),
  name                    TEXT NOT NULL,
  currency                TEXT NOT NULL CHECK (length(currency) = 3), -- for reports
  fiscal_year_start_month INTEGER NOT NULL CHECK (fiscal_year_start_month BETWEEN 1 AND 12),
  version                 INTEGER NOT NULL DEFAULT 1,
  created_at              TEXT NOT NULL
) STRICT, WITHOUT ROWID;

CREATE TABLE membership (
  space_id   TEXT NOT NULL REFERENCES space (id),
  person_id  TEXT NOT NULL REFERENCES person (id),
  role       TEXT NOT NULL CHECK (role IN ('owner', 'editor', 'viewer')),
  created_at TEXT NOT NULL,
  PRIMARY KEY (space_id, person_id)
) STRICT, WITHOUT ROWID;

CREATE INDEX membership_person ON membership (person_id);

CREATE TRIGGER space_kind_fixed BEFORE UPDATE OF id, kind ON space
BEGIN SELECT RAISE(ABORT, 'the kind of a space cannot change'); END;

CREATE TRIGGER membership_private BEFORE INSERT ON membership
WHEN (SELECT kind FROM space WHERE id = NEW.space_id) = 'private'
  AND EXISTS (SELECT 1 FROM membership WHERE space_id = NEW.space_id)
BEGIN SELECT RAISE(ABORT, 'a private space has one member'); END;

CREATE TRIGGER membership_fixed BEFORE UPDATE OF space_id, person_id ON membership
BEGIN SELECT RAISE(ABORT, 'a membership cannot move'); END;

ALTER TABLE audit_event ADD COLUMN space_id TEXT REFERENCES space (id);
ALTER TABLE audit_event ADD COLUMN subject_id TEXT; -- the changed record or person
