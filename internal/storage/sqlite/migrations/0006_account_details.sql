ALTER TABLE account ADD COLUMN kind TEXT NOT NULL DEFAULT 'category'
  CHECK (kind IN ('bank', 'cash', 'card', 'category', 'opening'));
ALTER TABLE account ADD COLUMN name TEXT NOT NULL DEFAULT '';
ALTER TABLE account ADD COLUMN institution TEXT NOT NULL DEFAULT '';
ALTER TABLE account ADD COLUMN reference TEXT NOT NULL DEFAULT '' CHECK (length(reference) <= 4); -- never a full number
ALTER TABLE account ADD COLUMN parent_id TEXT REFERENCES account (id);
ALTER TABLE account ADD COLUMN closed INTEGER NOT NULL DEFAULT 0 CHECK (closed IN (0, 1));
ALTER TABLE account ADD COLUMN version INTEGER NOT NULL DEFAULT 1;

-- Each space has one account for opening balances.
CREATE UNIQUE INDEX account_opening ON account (space_id) WHERE kind = 'opening';
CREATE INDEX account_parent ON account (parent_id);

DROP TRIGGER account_fixed;
CREATE TRIGGER account_fixed BEFORE UPDATE OF id, space_id, type, currency, kind, parent_id ON account
BEGIN SELECT RAISE(ABORT, 'the kind and currency of an account cannot change'); END;

CREATE TRIGGER account_insert BEFORE INSERT ON account
BEGIN
  SELECT RAISE(ABORT, 'kind, type and currency do not fit') WHERE NOT CASE NEW.kind
    WHEN 'bank' THEN NEW.type = 'asset' AND NEW.currency IS NOT NULL
    WHEN 'cash' THEN NEW.type = 'asset' AND NEW.currency IS NOT NULL
    WHEN 'card' THEN NEW.type = 'liability' AND NEW.currency IS NOT NULL
    WHEN 'category' THEN NEW.type IN ('income', 'expense') AND NEW.currency IS NULL
    ELSE NEW.type = 'equity' AND NEW.currency IS NULL END;
  SELECT RAISE(ABORT, 'not a possible parent') WHERE NEW.parent_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM account WHERE id = NEW.parent_id AND space_id = NEW.space_id AND type = NEW.type
      AND kind = 'category' AND NEW.kind = 'category' AND parent_id IS NULL);
END;

DROP TRIGGER posting_insert;
CREATE TRIGGER posting_insert BEFORE INSERT ON posting
BEGIN
  SELECT RAISE(ABORT, 'entries cannot be changed') WHERE (SELECT sealed FROM entry WHERE id = NEW.entry_id) = 1;
  SELECT RAISE(ABORT, 'the account has another currency')
    WHERE (SELECT currency FROM account WHERE id = NEW.account_id) <> NEW.currency;
  SELECT RAISE(ABORT, 'the account is closed') WHERE (SELECT closed FROM account WHERE id = NEW.account_id) = 1;
END;
