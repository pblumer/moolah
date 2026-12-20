-- What people decided about recurring payments. Nothing here is a transaction.
CREATE TABLE recurring (
  id           TEXT PRIMARY KEY,
  space_id     TEXT NOT NULL REFERENCES space (id),
  state        TEXT NOT NULL CHECK (state IN ('confirmed', 'rejected')),
  counterparty TEXT NOT NULL CHECK (counterparty <> ''),
  category_id  TEXT NOT NULL,
  months       INTEGER NOT NULL CHECK (months IN (1, 2, 3, 6, 12)), -- from one payment to the next
  due          TEXT NOT NULL CHECK (due GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]' AND date(due) IS due), -- one of the days
  minor        INTEGER NOT NULL CHECK (minor BETWEEN 1 AND 1000000000000000),
  currency     TEXT NOT NULL CHECK (length(currency) = 3),
  scale        INTEGER NOT NULL CHECK (scale BETWEEN 0 AND 18),
  version      INTEGER NOT NULL DEFAULT 1,
  changed_by   TEXT NOT NULL REFERENCES person (id),
  changed_at   TEXT NOT NULL,
  UNIQUE (space_id, id),
  FOREIGN KEY (space_id, category_id) REFERENCES account (space_id, id)
) STRICT, WITHOUT ROWID;

-- The payments behind a decision, so that they are not proposed again. A
-- transaction can have several categories, and each is decided for itself.
CREATE TABLE recurring_payment (
  space_id       TEXT NOT NULL,
  transaction_id TEXT NOT NULL,
  category_id    TEXT NOT NULL, -- at the time of the decision
  recurring_id   TEXT NOT NULL,
  PRIMARY KEY (space_id, transaction_id, category_id),
  FOREIGN KEY (space_id, recurring_id) REFERENCES recurring (space_id, id),
  FOREIGN KEY (space_id, transaction_id) REFERENCES entry (space_id, id),
  FOREIGN KEY (space_id, category_id) REFERENCES account (space_id, id)
) STRICT, WITHOUT ROWID;
CREATE INDEX recurring_payment_of ON recurring_payment (space_id, recurring_id);

CREATE TRIGGER recurring_insert BEFORE INSERT ON recurring
BEGIN
  SELECT RAISE(ABORT, 'a recurring payment needs a category') WHERE NOT EXISTS (
    SELECT 1 FROM account WHERE id = NEW.category_id AND kind = 'category' AND uncategorized = 0);
END;
CREATE TRIGGER recurring_update BEFORE UPDATE ON recurring
BEGIN
  SELECT RAISE(ABORT, 'a recurring payment stays in its space') WHERE NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id;
  SELECT RAISE(ABORT, 'a recurring payment needs a category') WHERE NOT EXISTS (
    SELECT 1 FROM account WHERE id = NEW.category_id AND kind = 'category' AND uncategorized = 0);
END;
CREATE TRIGGER recurring_payment_insert BEFORE INSERT ON recurring_payment
BEGIN
  SELECT RAISE(ABORT, 'only expenses and income can come back') WHERE NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.transaction_id AND transaction_id = id AND kind IN ('expense', 'income'));
END;
CREATE TRIGGER recurring_payment_update BEFORE UPDATE ON recurring_payment
BEGIN SELECT RAISE(ABORT, 'the payments behind a decision cannot change'); END;
