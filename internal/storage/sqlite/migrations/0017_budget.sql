-- A budget has twelve months from the first one. What is planned stands in its
-- revisions: at most one draft and one that is adopted.
CREATE TABLE budget (
  id          TEXT PRIMARY KEY,
  space_id    TEXT NOT NULL REFERENCES space (id),
  first_month TEXT NOT NULL CHECK (first_month GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]' AND substr(first_month, 6) BETWEEN '01' AND '12'),
  currency    TEXT NOT NULL CHECK (length(currency) = 3),
  scale       INTEGER NOT NULL CHECK (scale BETWEEN 0 AND 18),
  UNIQUE (space_id, id),
  UNIQUE (space_id, first_month)
) STRICT, WITHOUT ROWID;

CREATE TRIGGER budget_insert BEFORE INSERT ON budget
BEGIN
  SELECT RAISE(ABORT, 'budgets of a space cannot overlap') WHERE EXISTS (SELECT 1 FROM budget WHERE space_id = NEW.space_id
    AND abs(substr(first_month, 1, 4) * 12 + substr(first_month, 6) - substr(NEW.first_month, 1, 4) * 12 - substr(NEW.first_month, 6)) < 12);
END;
CREATE TRIGGER budget_update BEFORE UPDATE ON budget
BEGIN SELECT RAISE(ABORT, 'the period and currency of a budget cannot change'); END;

CREATE TABLE budget_revision (
  id         TEXT PRIMARY KEY,
  space_id   TEXT NOT NULL,
  budget_id  TEXT NOT NULL,
  number     INTEGER NOT NULL CHECK (number > 0),
  state      TEXT NOT NULL DEFAULT 'draft' CHECK (state IN ('draft', 'adopted', 'archived')),
  version    INTEGER NOT NULL DEFAULT 1, -- counts the changes of a draft
  created_by TEXT NOT NULL REFERENCES person (id),
  created_at TEXT NOT NULL,
  adopted_by TEXT REFERENCES person (id),
  adopted_at TEXT,
  UNIQUE (space_id, id),
  UNIQUE (budget_id, number),
  FOREIGN KEY (space_id, budget_id) REFERENCES budget (space_id, id),
  CHECK ((adopted_by IS NULL) = (state = 'draft') AND (adopted_at IS NULL) = (state = 'draft'))
) STRICT, WITHOUT ROWID;
CREATE UNIQUE INDEX budget_one_draft ON budget_revision (budget_id) WHERE state = 'draft';
CREATE UNIQUE INDEX budget_one_adopted ON budget_revision (budget_id) WHERE state = 'adopted';

-- The amounts are in the currency of the budget and never negative. Payments
-- to and from other spaces have no category.
CREATE TABLE budget_line (
  revision_id TEXT NOT NULL,
  line        TEXT NOT NULL, -- the category, 'sent' or 'received'
  space_id    TEXT NOT NULL,
  category_id TEXT,
  m1  INTEGER NOT NULL CHECK (m1  BETWEEN 0 AND 1000000000000000),
  m2  INTEGER NOT NULL CHECK (m2  BETWEEN 0 AND 1000000000000000),
  m3  INTEGER NOT NULL CHECK (m3  BETWEEN 0 AND 1000000000000000),
  m4  INTEGER NOT NULL CHECK (m4  BETWEEN 0 AND 1000000000000000),
  m5  INTEGER NOT NULL CHECK (m5  BETWEEN 0 AND 1000000000000000),
  m6  INTEGER NOT NULL CHECK (m6  BETWEEN 0 AND 1000000000000000),
  m7  INTEGER NOT NULL CHECK (m7  BETWEEN 0 AND 1000000000000000),
  m8  INTEGER NOT NULL CHECK (m8  BETWEEN 0 AND 1000000000000000),
  m9  INTEGER NOT NULL CHECK (m9  BETWEEN 0 AND 1000000000000000),
  m10 INTEGER NOT NULL CHECK (m10 BETWEEN 0 AND 1000000000000000),
  m11 INTEGER NOT NULL CHECK (m11 BETWEEN 0 AND 1000000000000000),
  m12 INTEGER NOT NULL CHECK (m12 BETWEEN 0 AND 1000000000000000),
  PRIMARY KEY (revision_id, line),
  FOREIGN KEY (space_id, revision_id) REFERENCES budget_revision (space_id, id),
  FOREIGN KEY (space_id, category_id) REFERENCES account (space_id, id),
  CHECK (category_id IS line OR category_id IS NULL AND line IN ('sent', 'received'))
) STRICT, WITHOUT ROWID;

CREATE TRIGGER budget_revision_insert BEFORE INSERT ON budget_revision WHEN NEW.state <> 'draft'
BEGIN SELECT RAISE(ABORT, 'a revision starts as a draft'); END;

CREATE TRIGGER budget_revision_update BEFORE UPDATE ON budget_revision
BEGIN
  SELECT RAISE(ABORT, 'the origin of a revision cannot change') WHERE NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id
    OR NEW.budget_id IS NOT OLD.budget_id OR NEW.number IS NOT OLD.number OR NEW.created_by IS NOT OLD.created_by OR NEW.created_at IS NOT OLD.created_at;
  SELECT RAISE(ABORT, 'a revision is adopted once and archived once') WHERE NOT (
    OLD.state = 'draft' AND NEW.state IN ('draft', 'adopted')
    OR OLD.state = 'adopted' AND NEW.state = 'archived' AND NEW.version = OLD.version
      AND NEW.adopted_by IS OLD.adopted_by AND NEW.adopted_at IS OLD.adopted_at);
  SELECT RAISE(ABORT, 'an empty budget cannot be adopted') WHERE NEW.state = 'adopted'
    AND NOT EXISTS (SELECT 1 FROM budget_line WHERE revision_id = OLD.id);
END;

CREATE TRIGGER budget_revision_delete BEFORE DELETE ON budget_revision WHEN OLD.state <> 'draft'
BEGIN SELECT RAISE(ABORT, 'only drafts can be deleted'); END;

CREATE TRIGGER budget_line_insert BEFORE INSERT ON budget_line
BEGIN
  SELECT RAISE(ABORT, 'only drafts can change') WHERE (SELECT state FROM budget_revision WHERE id = NEW.revision_id) IS NOT 'draft';
  SELECT RAISE(ABORT, 'a budget line needs a category') WHERE NEW.category_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM account WHERE id = NEW.category_id AND kind = 'category' AND uncategorized = 0);
  SELECT RAISE(ABORT, 'a category and its subcategory cannot both have a line') WHERE EXISTS (
    SELECT 1 FROM budget_line l JOIN account a ON a.id = l.category_id WHERE l.revision_id = NEW.revision_id
      AND (a.parent_id = NEW.category_id OR a.id = (SELECT parent_id FROM account WHERE id = NEW.category_id)));
END;
CREATE TRIGGER budget_line_update BEFORE UPDATE ON budget_line
BEGIN SELECT RAISE(ABORT, 'lines are replaced, not changed'); END;
CREATE TRIGGER budget_line_delete BEFORE DELETE ON budget_line
WHEN (SELECT state FROM budget_revision WHERE id = OLD.revision_id) IS NOT 'draft'
BEGIN SELECT RAISE(ABORT, 'only drafts can change'); END;
