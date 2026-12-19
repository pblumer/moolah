-- Importing statements, see ADR-0011. A reviewer may prepare an import but not
-- book it. A check can only change by rebuilding its table.
DROP TRIGGER membership_private;
DROP TRIGGER membership_fixed;
CREATE TABLE new_membership (
  space_id   TEXT NOT NULL REFERENCES space (id),
  person_id  TEXT NOT NULL REFERENCES person (id),
  role       TEXT NOT NULL CHECK (role IN ('owner', 'editor', 'reviewer', 'viewer')),
  created_at TEXT NOT NULL,
  PRIMARY KEY (space_id, person_id)
) STRICT, WITHOUT ROWID;
INSERT INTO new_membership SELECT space_id, person_id, role, created_at FROM membership;
DROP TABLE membership;
ALTER TABLE new_membership RENAME TO membership;
CREATE INDEX membership_person ON membership (person_id);

CREATE TRIGGER membership_private BEFORE INSERT ON membership
WHEN (SELECT kind FROM space WHERE id = NEW.space_id) = 'private'
  AND EXISTS (SELECT 1 FROM membership WHERE space_id = NEW.space_id)
BEGIN SELECT RAISE(ABORT, 'a private space has one member'); END;

CREATE TRIGGER membership_fixed BEFORE UPDATE OF space_id, person_id ON membership
BEGIN SELECT RAISE(ABORT, 'a membership cannot move'); END;

-- Marks the two categories for rows that were booked without one.
ALTER TABLE account ADD COLUMN uncategorized INTEGER NOT NULL DEFAULT 0
  CHECK (uncategorized IN (0, 1));
CREATE UNIQUE INDEX account_uncategorized ON account (space_id, type) WHERE uncategorized = 1;

CREATE TRIGGER account_uncategorized_insert BEFORE INSERT ON account
WHEN NEW.uncategorized = 1 AND (NEW.kind <> 'category' OR NEW.parent_id IS NOT NULL)
BEGIN SELECT RAISE(ABORT, 'only a main category can collect rows without one'); END;
CREATE TRIGGER account_uncategorized_fixed BEFORE UPDATE OF uncategorized ON account
BEGIN SELECT RAISE(ABORT, 'this property of a category cannot change'); END;

-- The rows of a file for one account. A draft counts nowhere and can be
-- deleted; afterwards it can only be booked and then undone.
CREATE TABLE statement_import (
  id                TEXT PRIMARY KEY,
  space_id          TEXT NOT NULL REFERENCES space (id),
  account_id        TEXT NOT NULL,
  format            TEXT NOT NULL CHECK (format IN ('camt.053', 'csv')),
  source            TEXT NOT NULL, -- files with the same source write the same text for the same payment
  mapping           TEXT NOT NULL, -- of the columns of a CSV file, as JSON
  fingerprint       BLOB NOT NULL CHECK (length(fingerprint) = 32), -- of the file
  part              INTEGER NOT NULL CHECK (part > 0), -- number of the account in the file
  unique_references INTEGER NOT NULL CHECK (unique_references IN (0, 1)),
  account_ending    TEXT NOT NULL CHECK (length(account_ending) <= 4), -- never a full number
  statements        TEXT NOT NULL, -- periods and balances, as JSON
  state             TEXT NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'booked', 'undone')),
  version           INTEGER NOT NULL DEFAULT 1, -- counts the changes of a draft
  created_by        TEXT NOT NULL REFERENCES person (id),
  created_at        TEXT NOT NULL,
  booked_by         TEXT REFERENCES person (id),
  booked_at         TEXT,
  undone_by         TEXT REFERENCES person (id),
  undone_at         TEXT,
  UNIQUE (space_id, id),
  UNIQUE (id, account_id),
  FOREIGN KEY (space_id, account_id) REFERENCES account (space_id, id),
  CHECK ((booked_by IS NULL) = (state = 'draft') AND (booked_at IS NULL) = (state = 'draft')),
  CHECK ((undone_by IS NULL) = (state <> 'undone') AND (undone_at IS NULL) = (state <> 'undone'))
) STRICT, WITHOUT ROWID;
CREATE INDEX statement_import_file ON statement_import (space_id, account_id, fingerprint);

-- A row with a transaction is a statement line: it says that the bank has this
-- transaction, too. Its content is what the bank wrote and never changes.
CREATE TABLE statement_row (
  import_id         TEXT NOT NULL,
  number            INTEGER NOT NULL CHECK (number > 0),
  space_id          TEXT NOT NULL,
  account_id        TEXT NOT NULL,
  statement         INTEGER NOT NULL, -- in the file, if there are several for the account
  position          INTEGER NOT NULL,
  detail            INTEGER NOT NULL,
  booked            TEXT NOT NULL, -- days can be missing
  value             TEXT NOT NULL,
  minor             INTEGER,
  currency          TEXT,
  scale             INTEGER,
  original_minor    INTEGER,
  original_currency TEXT,
  original_scale    INTEGER,
  text              TEXT NOT NULL,
  counterparty      TEXT NOT NULL,
  bank_reference    TEXT NOT NULL,
  payment_reference TEXT NOT NULL,
  reversal          INTEGER NOT NULL CHECK (reversal IN (0, 1)),
  problems          TEXT NOT NULL, -- codes, as JSON
  notes             TEXT NOT NULL,

  -- What a person decided, and for which state of the row.
  action            TEXT NOT NULL DEFAULT '' CHECK (action IN ('', 'book', 'skip', 'connect')),
  action_for        TEXT NOT NULL DEFAULT '',
  category_id       TEXT,
  connect_id        TEXT,

  -- The result of booking.
  state             TEXT NOT NULL DEFAULT '' CHECK (state IN ('', 'new', 'present', 'uncertain', 'faulty')),
  transaction_id    TEXT,
  created           INTEGER NOT NULL DEFAULT 0 CHECK (created IN (0, 1)), -- 0: the transaction existed before
  released          INTEGER NOT NULL DEFAULT 0 CHECK (released IN (0, 1)), -- by undoing the import

  PRIMARY KEY (import_id, number),
  FOREIGN KEY (space_id, import_id) REFERENCES statement_import (space_id, id),
  FOREIGN KEY (import_id, account_id) REFERENCES statement_import (id, account_id),
  FOREIGN KEY (space_id, category_id) REFERENCES account (space_id, id),
  FOREIGN KEY (space_id, connect_id) REFERENCES entry (space_id, id),
  FOREIGN KEY (space_id, transaction_id) REFERENCES entry (space_id, id),
  CHECK ((minor IS NULL) = (currency IS NULL) AND (minor IS NULL) = (scale IS NULL)),
  CHECK ((original_minor IS NULL) = (original_currency IS NULL) AND (original_minor IS NULL) = (original_scale IS NULL)),
  CHECK ((action = 'connect') = (connect_id IS NOT NULL)),
  CHECK (transaction_id IS NOT NULL OR created = 0 AND released = 0)
) STRICT, WITHOUT ROWID;

CREATE UNIQUE INDEX statement_line ON statement_row (account_id, transaction_id) WHERE transaction_id IS NOT NULL AND released = 0;
CREATE INDEX statement_line_day ON statement_row (account_id, booked) WHERE transaction_id IS NOT NULL AND released = 0;
CREATE INDEX statement_line_reference ON statement_row (account_id, bank_reference) WHERE transaction_id IS NOT NULL AND released = 0;
CREATE INDEX statement_row_transaction ON statement_row (transaction_id) WHERE transaction_id IS NOT NULL;

CREATE TRIGGER statement_import_insert BEFORE INSERT ON statement_import
BEGIN
  SELECT RAISE(ABORT, 'an import starts as a draft') WHERE NEW.state <> 'draft';
  SELECT RAISE(ABORT, 'statements belong to a bank, cash or card account') WHERE NOT EXISTS (
    SELECT 1 FROM account WHERE id = NEW.account_id AND kind IN ('bank', 'cash', 'card'));
END;

CREATE TRIGGER statement_import_update BEFORE UPDATE ON statement_import
BEGIN
  SELECT RAISE(ABORT, 'the content of an import cannot change') WHERE NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id
    OR NEW.account_id IS NOT OLD.account_id OR NEW.format IS NOT OLD.format OR NEW.source IS NOT OLD.source
    OR NEW.mapping IS NOT OLD.mapping OR NEW.fingerprint IS NOT OLD.fingerprint OR NEW.part IS NOT OLD.part
    OR NEW.unique_references IS NOT OLD.unique_references OR NEW.account_ending IS NOT OLD.account_ending
    OR NEW.statements IS NOT OLD.statements OR NEW.created_by IS NOT OLD.created_by OR NEW.created_at IS NOT OLD.created_at;
  SELECT RAISE(ABORT, 'an import is booked once and undone once') WHERE NOT (
    OLD.state = 'draft' AND NEW.state IN ('draft', 'booked')
    OR OLD.state = 'booked' AND NEW.state = 'undone' AND NEW.booked_by IS OLD.booked_by AND NEW.booked_at IS OLD.booked_at
      AND NEW.version = OLD.version);
  SELECT RAISE(ABORT, 'the lines must be released first') WHERE NEW.state = 'undone' AND EXISTS (
    SELECT 1 FROM statement_row WHERE import_id = OLD.id AND transaction_id IS NOT NULL AND released = 0);
END;

CREATE TRIGGER statement_import_delete BEFORE DELETE ON statement_import WHEN OLD.state <> 'draft'
BEGIN SELECT RAISE(ABORT, 'only drafts can be deleted'); END;

CREATE TRIGGER statement_row_insert BEFORE INSERT ON statement_row
BEGIN
  SELECT RAISE(ABORT, 'rows belong to a draft') WHERE (SELECT state FROM statement_import WHERE id = NEW.import_id) IS NOT 'draft';
  SELECT RAISE(ABORT, 'a new row has no result') WHERE NEW.state <> '' OR NEW.transaction_id IS NOT NULL;
END;

CREATE TRIGGER statement_row_update BEFORE UPDATE ON statement_row
BEGIN
  SELECT RAISE(ABORT, 'what the bank wrote cannot change') WHERE NEW.import_id IS NOT OLD.import_id OR NEW.number IS NOT OLD.number
    OR NEW.space_id IS NOT OLD.space_id OR NEW.account_id IS NOT OLD.account_id OR NEW.statement IS NOT OLD.statement
    OR NEW.position IS NOT OLD.position OR NEW.detail IS NOT OLD.detail OR NEW.booked IS NOT OLD.booked OR NEW.value IS NOT OLD.value
    OR NEW.minor IS NOT OLD.minor OR NEW.currency IS NOT OLD.currency OR NEW.scale IS NOT OLD.scale
    OR NEW.original_minor IS NOT OLD.original_minor OR NEW.original_currency IS NOT OLD.original_currency
    OR NEW.original_scale IS NOT OLD.original_scale OR NEW.text IS NOT OLD.text OR NEW.counterparty IS NOT OLD.counterparty
    OR NEW.bank_reference IS NOT OLD.bank_reference OR NEW.payment_reference IS NOT OLD.payment_reference
    OR NEW.reversal IS NOT OLD.reversal OR NEW.problems IS NOT OLD.problems OR NEW.notes IS NOT OLD.notes;
  SELECT RAISE(ABORT, 'only drafts can change') WHERE (SELECT state FROM statement_import WHERE id = OLD.import_id) <> 'draft'
    AND (NEW.action IS NOT OLD.action OR NEW.action_for IS NOT OLD.action_for OR NEW.category_id IS NOT OLD.category_id
      OR NEW.connect_id IS NOT OLD.connect_id OR NEW.state IS NOT OLD.state OR NEW.transaction_id IS NOT OLD.transaction_id
      OR NEW.created IS NOT OLD.created);
  SELECT RAISE(ABORT, 'a line keeps its transaction') WHERE OLD.transaction_id IS NOT NULL
    AND (NEW.transaction_id IS NOT OLD.transaction_id OR NEW.created IS NOT OLD.created);
  SELECT RAISE(ABORT, 'a line needs a transaction of its account') WHERE OLD.transaction_id IS NULL AND NEW.transaction_id IS NOT NULL
    AND NOT EXISTS (SELECT 1 FROM entry e JOIN posting p ON p.entry_id = e.id
      WHERE e.transaction_id = NEW.transaction_id AND p.account_id = NEW.account_id);
  SELECT RAISE(ABORT, 'only lines of a booked import can be released') WHERE NEW.released IS NOT OLD.released
    AND (NEW.released = 0 OR (SELECT state FROM statement_import WHERE id = OLD.import_id) <> 'booked');
END;

CREATE TRIGGER statement_row_delete BEFORE DELETE ON statement_row
WHEN (SELECT state FROM statement_import WHERE id = OLD.import_id) <> 'draft'
BEGIN SELECT RAISE(ABORT, 'only drafts can be deleted'); END;
