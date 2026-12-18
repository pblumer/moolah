-- The triggers are the second line behind the checks of the application. Later
-- migrations that rebuild one of these tables must create its triggers again.

CREATE TABLE account (
  id         TEXT PRIMARY KEY,
  space_id   TEXT NOT NULL REFERENCES space (id),
  type       TEXT NOT NULL CHECK (type IN ('asset', 'liability', 'income', 'expense', 'equity')),
  currency   TEXT CHECK (length(currency) = 3), -- NULL: any currency
  created_at TEXT NOT NULL,
  UNIQUE (space_id, id)
) STRICT, WITHOUT ROWID;

CREATE TRIGGER account_fixed BEFORE UPDATE OF id, space_id, type, currency ON account
BEGIN SELECT RAISE(ABORT, 'the type and currency of an account cannot change'); END;

-- An entry is inserted, gets its postings and is then sealed, all in one
-- transaction. Sealing checks it, and nothing can change afterwards.
CREATE TABLE entry (
  id          TEXT PRIMARY KEY,
  space_id    TEXT NOT NULL REFERENCES space (id),
  date        TEXT NOT NULL CHECK (date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]' AND date(date) IS date),
  reverses_id TEXT UNIQUE, -- an entry can be reversed once
  created_by  TEXT NOT NULL REFERENCES person (id),
  created_at  TEXT NOT NULL,
  sealed      INTEGER NOT NULL DEFAULT 0 CHECK (sealed IN (0, 1)),
  UNIQUE (space_id, id),
  FOREIGN KEY (space_id, reverses_id) REFERENCES entry (space_id, id)
) STRICT, WITHOUT ROWID;

CREATE INDEX entry_date ON entry (space_id, date);

CREATE TABLE posting (
  entry_id   TEXT NOT NULL,
  position   INTEGER NOT NULL,
  space_id   TEXT NOT NULL,
  account_id TEXT NOT NULL,
  minor      INTEGER NOT NULL CHECK (minor <> 0 AND minor BETWEEN -1000000000000000 AND 1000000000000000),
  currency   TEXT NOT NULL CHECK (length(currency) = 3),
  scale      INTEGER NOT NULL CHECK (scale BETWEEN 0 AND 18),
  PRIMARY KEY (entry_id, position),
  FOREIGN KEY (space_id, entry_id) REFERENCES entry (space_id, id),
  FOREIGN KEY (space_id, account_id) REFERENCES account (space_id, id)
) STRICT, WITHOUT ROWID;

CREATE INDEX posting_account ON posting (space_id, account_id, currency, scale, minor, entry_id);

CREATE TRIGGER entry_starts_open BEFORE INSERT ON entry WHEN NEW.sealed <> 0
BEGIN SELECT RAISE(ABORT, 'an entry must be sealed after its postings'); END;

CREATE TRIGGER entry_seal BEFORE UPDATE ON entry
BEGIN
  SELECT RAISE(ABORT, 'entries cannot be changed') WHERE OLD.sealed = 1 OR NEW.sealed <> 1
    OR NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id OR NEW.date IS NOT OLD.date
    OR NEW.reverses_id IS NOT OLD.reverses_id OR NEW.created_by IS NOT OLD.created_by OR NEW.created_at IS NOT OLD.created_at;
  SELECT RAISE(ABORT, 'an entry needs two postings')
    WHERE (SELECT count(*) FROM posting WHERE entry_id = OLD.id) < 2;
  SELECT RAISE(ABORT, 'the entry does not balance')
    WHERE EXISTS (SELECT 1 FROM posting WHERE entry_id = OLD.id GROUP BY currency HAVING sum(minor) <> 0 OR min(scale) <> max(scale));
  SELECT RAISE(ABORT, 'a reversal must be the exact opposite')
    WHERE OLD.reverses_id IS NOT NULL AND (
      EXISTS (SELECT 1 FROM entry WHERE id = OLD.reverses_id AND (reverses_id IS NOT NULL OR sealed <> 1))
      OR EXISTS (SELECT position, account_id, minor, currency, scale FROM posting WHERE entry_id = OLD.reverses_id
        EXCEPT SELECT position, account_id, -minor, currency, scale FROM posting WHERE entry_id = OLD.id)
      OR EXISTS (SELECT position, account_id, -minor, currency, scale FROM posting WHERE entry_id = OLD.id
        EXCEPT SELECT position, account_id, minor, currency, scale FROM posting WHERE entry_id = OLD.reverses_id));
END;

CREATE TRIGGER entry_no_delete BEFORE DELETE ON entry
BEGIN SELECT RAISE(ABORT, 'entries cannot be deleted'); END;

CREATE TRIGGER posting_insert BEFORE INSERT ON posting
BEGIN
  SELECT RAISE(ABORT, 'entries cannot be changed') WHERE (SELECT sealed FROM entry WHERE id = NEW.entry_id) = 1;
  SELECT RAISE(ABORT, 'the account has another currency')
    WHERE (SELECT currency FROM account WHERE id = NEW.account_id) <> NEW.currency;
END;

CREATE TRIGGER posting_no_update BEFORE UPDATE ON posting
BEGIN SELECT RAISE(ABORT, 'postings cannot be changed'); END;

CREATE TRIGGER posting_no_delete BEFORE DELETE ON posting
BEGIN SELECT RAISE(ABORT, 'postings cannot be deleted'); END;

-- Makes commands repeatable: the ID comes from the client.
CREATE TABLE operation (
  space_id     TEXT NOT NULL REFERENCES space (id),
  id           TEXT NOT NULL,
  content_hash BLOB NOT NULL CHECK (length(content_hash) = 32), -- kind, person and input
  result_id    TEXT NOT NULL,
  created_at   TEXT NOT NULL,
  PRIMARY KEY (space_id, id)
) STRICT, WITHOUT ROWID;
