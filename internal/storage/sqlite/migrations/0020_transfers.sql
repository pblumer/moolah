-- Regular transfers between own accounts and the payment of card bills, as
-- people decided about them. Nothing here is a transaction.
CREATE TABLE regular_transfer (
  id         TEXT PRIMARY KEY,
  space_id   TEXT NOT NULL REFERENCES space (id),
  state      TEXT NOT NULL CHECK (state IN ('confirmed', 'rejected')),
  from_id    TEXT NOT NULL,
  to_id      TEXT NOT NULL CHECK (to_id <> from_id),
  months     INTEGER NOT NULL CHECK (months IN (1, 2, 3, 6, 12)),
  due        TEXT NOT NULL CHECK (due GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]' AND date(due) IS due),
  minor      INTEGER CHECK (minor BETWEEN 1 AND 1000000000000000), -- NULL: what the card owed at the end of the month before
  currency   TEXT NOT NULL CHECK (length(currency) = 3),
  scale      INTEGER NOT NULL CHECK (scale BETWEEN 0 AND 18),
  version    INTEGER NOT NULL DEFAULT 1,
  changed_by TEXT NOT NULL REFERENCES person (id),
  changed_at TEXT NOT NULL,
  UNIQUE (space_id, id),
  FOREIGN KEY (space_id, from_id) REFERENCES account (space_id, id),
  FOREIGN KEY (space_id, to_id) REFERENCES account (space_id, id)
) STRICT, WITHOUT ROWID;

-- The transfers behind a decision, so that they are not proposed again.
CREATE TABLE regular_transfer_payment (
  space_id       TEXT NOT NULL,
  transaction_id TEXT NOT NULL,
  transfer_id    TEXT NOT NULL,
  PRIMARY KEY (space_id, transaction_id),
  FOREIGN KEY (space_id, transfer_id) REFERENCES regular_transfer (space_id, id),
  FOREIGN KEY (space_id, transaction_id) REFERENCES entry (space_id, id)
) STRICT, WITHOUT ROWID;
CREATE INDEX regular_transfer_payment_of ON regular_transfer_payment (space_id, transfer_id);

CREATE TRIGGER regular_transfer_insert BEFORE INSERT ON regular_transfer
BEGIN
  SELECT RAISE(ABORT, 'a regular transfer is between accounts with its currency') WHERE (SELECT count(*) FROM account
    WHERE id IN (NEW.from_id, NEW.to_id) AND kind IN ('bank', 'cash', 'card') AND currency = NEW.currency) <> 2;
  SELECT RAISE(ABORT, 'only a card bill has no amount') WHERE NEW.minor IS NULL AND (SELECT kind FROM account WHERE id = NEW.to_id) <> 'card';
END;
CREATE TRIGGER regular_transfer_update BEFORE UPDATE ON regular_transfer
BEGIN
  SELECT RAISE(ABORT, 'a regular transfer stays in its space') WHERE NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id;
  SELECT RAISE(ABORT, 'a regular transfer is between accounts with its currency') WHERE (SELECT count(*) FROM account
    WHERE id IN (NEW.from_id, NEW.to_id) AND kind IN ('bank', 'cash', 'card') AND currency = NEW.currency) <> 2;
  SELECT RAISE(ABORT, 'only a card bill has no amount') WHERE NEW.minor IS NULL AND (SELECT kind FROM account WHERE id = NEW.to_id) <> 'card';
END;
CREATE TRIGGER regular_transfer_payment_insert BEFORE INSERT ON regular_transfer_payment
BEGIN
  SELECT RAISE(ABORT, 'only transfers can be regular') WHERE NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.transaction_id AND transaction_id = id AND kind = 'transfer');
END;
CREATE TRIGGER regular_transfer_payment_update BEFORE UPDATE ON regular_transfer_payment
BEGIN SELECT RAISE(ABORT, 'the transfers behind a decision cannot change'); END;

-- Below this balance, the forecast of an account warns. Without a row, it is
-- zero for bank and cash accounts, and there is none for cards.
CREATE TABLE balance_limit (
  space_id   TEXT NOT NULL,
  account_id TEXT NOT NULL,
  minor      INTEGER NOT NULL CHECK (minor BETWEEN -1000000000000000 AND 1000000000000000),
  currency   TEXT NOT NULL CHECK (length(currency) = 3),
  scale      INTEGER NOT NULL CHECK (scale BETWEEN 0 AND 18),
  version    INTEGER NOT NULL DEFAULT 1,
  changed_by TEXT NOT NULL REFERENCES person (id),
  changed_at TEXT NOT NULL,
  PRIMARY KEY (space_id, account_id),
  FOREIGN KEY (space_id, account_id) REFERENCES account (space_id, id)
) STRICT, WITHOUT ROWID;

CREATE TRIGGER balance_limit_insert BEFORE INSERT ON balance_limit
BEGIN
  SELECT RAISE(ABORT, 'a limit is for an account with its currency') WHERE NOT EXISTS (
    SELECT 1 FROM account WHERE id = NEW.account_id AND kind IN ('bank', 'cash', 'card') AND currency = NEW.currency);
END;
CREATE TRIGGER balance_limit_update BEFORE UPDATE ON balance_limit
BEGIN
  SELECT RAISE(ABORT, 'a limit stays with its account') WHERE NEW.space_id IS NOT OLD.space_id OR NEW.account_id IS NOT OLD.account_id
    OR NEW.currency IS NOT OLD.currency;
END;
