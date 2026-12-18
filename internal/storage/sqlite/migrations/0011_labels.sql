-- Notes, counterparties and tags describe a transaction without changing what
-- it books. Each change adds a revision, and the last one counts.
CREATE TABLE label_name (
  id         TEXT PRIMARY KEY,
  space_id   TEXT NOT NULL REFERENCES space (id),
  kind       TEXT NOT NULL CHECK (kind IN ('counterparty', 'tag')),
  name       TEXT NOT NULL CHECK (name <> ''),
  key        TEXT NOT NULL, -- in lower case: the same name in another spelling is no new one
  created_at TEXT NOT NULL,
  UNIQUE (space_id, kind, key),
  UNIQUE (space_id, id)
) STRICT, WITHOUT ROWID;

CREATE TABLE label (
  transaction_id  TEXT NOT NULL,
  revision        INTEGER NOT NULL,
  space_id        TEXT NOT NULL,
  note            TEXT NOT NULL,
  counterparty_id TEXT,
  search          TEXT NOT NULL, -- all texts in lower case
  created_by      TEXT NOT NULL REFERENCES person (id),
  created_at      TEXT NOT NULL,
  PRIMARY KEY (transaction_id, revision),
  FOREIGN KEY (space_id, transaction_id) REFERENCES entry (space_id, id),
  FOREIGN KEY (space_id, counterparty_id) REFERENCES label_name (space_id, id)
) STRICT, WITHOUT ROWID;

-- The tags of a revision are written before it, so that none can follow later.
CREATE TABLE label_tag (
  transaction_id TEXT NOT NULL,
  revision       INTEGER NOT NULL,
  tag_id         TEXT NOT NULL,
  space_id       TEXT NOT NULL,
  PRIMARY KEY (transaction_id, revision, tag_id),
  FOREIGN KEY (transaction_id, revision) REFERENCES label (transaction_id, revision) DEFERRABLE INITIALLY DEFERRED,
  FOREIGN KEY (space_id, tag_id) REFERENCES label_name (space_id, id)
) STRICT, WITHOUT ROWID;

CREATE TRIGGER label_insert BEFORE INSERT ON label
BEGIN
  SELECT RAISE(ABORT, 'labels belong to the first entry of a transaction') WHERE NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.transaction_id AND transaction_id = id);
  SELECT RAISE(ABORT, 'revisions have no gaps') WHERE NEW.revision <> 1 + (
    SELECT coalesce(max(revision), 0) FROM label WHERE transaction_id = NEW.transaction_id);
  SELECT RAISE(ABORT, 'not a counterparty') WHERE NEW.counterparty_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM label_name WHERE id = NEW.counterparty_id AND kind = 'counterparty');
  SELECT RAISE(ABORT, 'a tag of another space') WHERE EXISTS (
    SELECT 1 FROM label_tag WHERE transaction_id = NEW.transaction_id AND revision = NEW.revision AND space_id <> NEW.space_id);
END;
CREATE TRIGGER label_no_update BEFORE UPDATE ON label
BEGIN SELECT RAISE(ABORT, 'a change of labels needs a new revision'); END;
CREATE TRIGGER label_no_delete BEFORE DELETE ON label
BEGIN SELECT RAISE(ABORT, 'labels cannot be deleted'); END;

CREATE TRIGGER label_tag_insert BEFORE INSERT ON label_tag
BEGIN
  SELECT RAISE(ABORT, 'a change of labels needs a new revision') WHERE EXISTS (
    SELECT 1 FROM label WHERE transaction_id = NEW.transaction_id AND revision = NEW.revision);
  SELECT RAISE(ABORT, 'not a tag') WHERE NOT EXISTS (SELECT 1 FROM label_name WHERE id = NEW.tag_id AND kind = 'tag');
END;
CREATE TRIGGER label_tag_no_update BEFORE UPDATE ON label_tag
BEGIN SELECT RAISE(ABORT, 'a change of labels needs a new revision'); END;
CREATE TRIGGER label_tag_no_delete BEFORE DELETE ON label_tag
BEGIN SELECT RAISE(ABORT, 'labels cannot be deleted'); END;

CREATE TRIGGER label_name_no_update BEFORE UPDATE ON label_name
BEGIN SELECT RAISE(ABORT, 'a name cannot change'); END;
CREATE TRIGGER label_name_no_delete BEFORE DELETE ON label_name
BEGIN SELECT RAISE(ABORT, 'a name cannot be deleted'); END;

-- With 100,000 entries, lists, search and reports need indexes that contain
-- everything they look at. For balances that includes the day of the entry.
DROP TRIGGER posting_insert;
DROP TRIGGER posting_no_update;
ALTER TABLE posting ADD COLUMN date TEXT NOT NULL DEFAULT '';
UPDATE posting SET date = (SELECT date FROM entry WHERE id = entry_id);
CREATE TRIGGER posting_insert BEFORE INSERT ON posting
BEGIN
  SELECT RAISE(ABORT, 'entries cannot be changed') WHERE (SELECT sealed FROM entry WHERE id = NEW.entry_id) = 1;
  SELECT RAISE(ABORT, 'the account has another currency')
    WHERE (SELECT currency FROM account WHERE id = NEW.account_id) <> NEW.currency;
  SELECT RAISE(ABORT, 'the account is closed') WHERE (SELECT closed FROM account WHERE id = NEW.account_id) = 1;
  SELECT RAISE(ABORT, 'a posting has the day of its entry')
    WHERE NEW.date <> (SELECT date FROM entry WHERE id = NEW.entry_id);
END;
CREATE TRIGGER posting_no_update BEFORE UPDATE ON posting
BEGIN SELECT RAISE(ABORT, 'postings cannot be changed'); END;
DROP INDEX posting_account;
CREATE INDEX posting_account ON posting (space_id, account_id, currency, scale, date, minor);
CREATE INDEX posting_amount ON posting (space_id, scale, minor);
DROP INDEX entry_date;
CREATE INDEX entry_date ON entry (space_id, date, transaction_id, reverses_id);

-- Almost every entry reverses nothing, so an index cannot help to find those;
-- the plus sign keeps SQLite from reading all of them for each new entry.
DROP TRIGGER entry_seal;
CREATE TRIGGER entry_seal BEFORE UPDATE ON entry
BEGIN
  SELECT RAISE(ABORT, 'entries cannot be changed') WHERE OLD.sealed = 1 OR NEW.sealed <> 1
    OR NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id OR NEW.date IS NOT OLD.date
    OR NEW.reverses_id IS NOT OLD.reverses_id OR NEW.created_by IS NOT OLD.created_by OR NEW.created_at IS NOT OLD.created_at
    OR NEW.kind IS NOT OLD.kind OR NEW.transaction_id IS NOT OLD.transaction_id OR NEW.refunds_id IS NOT OLD.refunds_id
    OR NEW.original_minor IS NOT OLD.original_minor OR NEW.original_currency IS NOT OLD.original_currency
    OR NEW.original_scale IS NOT OLD.original_scale;
  SELECT RAISE(ABORT, 'an entry needs two postings')
    WHERE (SELECT count(*) FROM posting WHERE entry_id = OLD.id) < 2;
  SELECT RAISE(ABORT, 'the entry does not balance')
    WHERE EXISTS (SELECT 1 FROM posting WHERE entry_id = OLD.id GROUP BY currency HAVING sum(minor) <> 0 OR min(scale) <> max(scale));
  SELECT RAISE(ABORT, 'a movement needs the clearing account, and nothing else does')
    WHERE OLD.kind <> 'journal' AND (OLD.kind IN ('sent', 'received')) <> EXISTS (
      SELECT 1 FROM posting p JOIN account a ON a.id = p.account_id WHERE p.entry_id = OLD.id AND a.kind = 'clearing');
  SELECT RAISE(ABORT, 'an exchange needs the account for exchanges, and nothing else does')
    WHERE OLD.kind <> 'journal' AND (OLD.kind = 'exchange') <> EXISTS (
      SELECT 1 FROM posting p JOIN account a ON a.id = p.account_id WHERE p.entry_id = OLD.id AND a.kind = 'exchange');
  SELECT RAISE(ABORT, 'the original amount must have another currency')
    WHERE EXISTS (SELECT 1 FROM posting WHERE entry_id = OLD.id AND currency = OLD.original_currency);
  SELECT RAISE(ABORT, 'a transaction has only one current version')
    WHERE OLD.reverses_id IS NULL AND EXISTS (SELECT 1 FROM entry e WHERE e.transaction_id = OLD.transaction_id
      AND e.id <> OLD.id AND +e.reverses_id IS NULL AND NOT EXISTS (SELECT 1 FROM entry WHERE reverses_id = e.id));
  SELECT RAISE(ABORT, 'a reversal must be the exact opposite')
    WHERE OLD.reverses_id IS NOT NULL AND (
      EXISTS (SELECT 1 FROM entry WHERE id = OLD.reverses_id AND (reverses_id IS NOT NULL OR sealed <> 1))
      OR EXISTS (SELECT position, account_id, minor, currency, scale FROM posting WHERE entry_id = OLD.reverses_id
        EXCEPT SELECT position, account_id, -minor, currency, scale FROM posting WHERE entry_id = OLD.id)
      OR EXISTS (SELECT position, account_id, -minor, currency, scale FROM posting WHERE entry_id = OLD.id
        EXCEPT SELECT position, account_id, minor, currency, scale FROM posting WHERE entry_id = OLD.reverses_id));
END;
