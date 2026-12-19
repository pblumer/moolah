-- Rules suggest a category, a counterparty and tags for payments. The first
-- one that fits counts. They can change; the audit trail says who did it.
CREATE TABLE rule (
  id               TEXT PRIMARY KEY,
  space_id         TEXT NOT NULL REFERENCES space (id),
  position         INTEGER NOT NULL,
  enabled          INTEGER NOT NULL CHECK (enabled IN (0, 1)),
  counterparty     TEXT NOT NULL, -- patterns: plain text, * stands for anything
  text             TEXT NOT NULL,
  min_minor        INTEGER CHECK (min_minor >= 0),
  max_minor        INTEGER CHECK (max_minor >= 0),
  currency         TEXT,
  scale            INTEGER,
  account_id       TEXT,
  category_id      TEXT,
  set_counterparty TEXT NOT NULL,
  tags             TEXT NOT NULL, -- as JSON
  version          INTEGER NOT NULL DEFAULT 1,
  changed_by       TEXT NOT NULL REFERENCES person (id),
  changed_at       TEXT NOT NULL,
  FOREIGN KEY (space_id, account_id) REFERENCES account (space_id, id),
  FOREIGN KEY (space_id, category_id) REFERENCES account (space_id, id),
  CHECK ((currency IS NULL) = (scale IS NULL) AND (currency IS NULL) = (min_minor IS NULL AND max_minor IS NULL)),
  CHECK (counterparty <> '' OR text <> '' OR account_id IS NOT NULL OR currency IS NOT NULL),
  CHECK (category_id IS NOT NULL OR set_counterparty <> '' OR tags <> '[]')
) STRICT, WITHOUT ROWID;
CREATE INDEX rule_order ON rule (space_id, position, id);

CREATE TRIGGER rule_insert BEFORE INSERT ON rule
BEGIN
  SELECT RAISE(ABORT, 'a rule needs an account with money and a category') WHERE
    NEW.account_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM account WHERE id = NEW.account_id AND kind IN ('bank', 'cash', 'card'))
    OR NEW.category_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM account WHERE id = NEW.category_id AND kind = 'category' AND uncategorized = 0);
END;
CREATE TRIGGER rule_update BEFORE UPDATE ON rule
BEGIN
  SELECT RAISE(ABORT, 'a rule stays in its space') WHERE NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id;
  SELECT RAISE(ABORT, 'a rule needs an account with money and a category') WHERE
    NEW.account_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM account WHERE id = NEW.account_id AND kind IN ('bank', 'cash', 'card'))
    OR NEW.category_id IS NOT NULL AND NOT EXISTS (SELECT 1 FROM account WHERE id = NEW.category_id AND kind = 'category' AND uncategorized = 0);
END;

-- A person can decide that a row has no category. Then no rule changes that.
ALTER TABLE statement_row ADD COLUMN category_chosen INTEGER NOT NULL DEFAULT 0 CHECK (category_chosen IN (0, 1));
CREATE TRIGGER statement_row_category BEFORE UPDATE ON statement_row WHEN NEW.category_chosen IS NOT OLD.category_chosen
BEGIN
  SELECT RAISE(ABORT, 'only drafts can change') WHERE (SELECT state FROM statement_import WHERE id = OLD.import_id) <> 'draft';
END;

-- How often a counterparty had which category
CREATE INDEX label_counterparty ON label (space_id, counterparty_id, transaction_id, revision) WHERE counterparty_id IS NOT NULL;
