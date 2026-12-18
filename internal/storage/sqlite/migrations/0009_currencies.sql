-- Several currencies, see ADR-0010. An exchange balances in each currency
-- through an account of the kind 'exchange', one per space.
DROP TRIGGER account_insert;
DROP TRIGGER entry_insert;
DROP TRIGGER entry_seal;
DROP INDEX account_single;
CREATE UNIQUE INDEX account_single ON account (space_id, kind) WHERE kind IN ('opening', 'clearing', 'exchange');

CREATE TRIGGER account_insert BEFORE INSERT ON account
BEGIN
  SELECT RAISE(ABORT, 'kind, type and currency do not fit') WHERE NOT CASE NEW.kind
    WHEN 'bank' THEN NEW.type = 'asset' AND NEW.currency IS NOT NULL
    WHEN 'cash' THEN NEW.type = 'asset' AND NEW.currency IS NOT NULL
    WHEN 'card' THEN NEW.type = 'liability' AND NEW.currency IS NOT NULL
    WHEN 'category' THEN NEW.type IN ('income', 'expense') AND NEW.currency IS NULL
    WHEN 'opening' THEN NEW.type = 'equity' AND NEW.currency IS NULL
    WHEN 'clearing' THEN NEW.type = 'equity' AND NEW.currency IS NULL
    WHEN 'exchange' THEN NEW.type = 'equity' AND NEW.currency IS NULL
    ELSE 0 END;
  SELECT RAISE(ABORT, 'not a possible parent') WHERE NEW.parent_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM account WHERE id = NEW.parent_id AND space_id = NEW.space_id AND type = NEW.type
      AND kind = 'category' AND NEW.kind = 'category' AND parent_id IS NULL);
END;

INSERT INTO account (id, space_id, kind, type, created_at)
  SELECT lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-8'
    || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))), id, 'exchange', 'equity', created_at FROM space;

-- What was paid abroad, for information. The postings have what was charged.
ALTER TABLE entry ADD COLUMN original_minor INTEGER CHECK (original_minor BETWEEN 1 AND 1000000000000000);
ALTER TABLE entry ADD COLUMN original_currency TEXT CHECK (length(original_currency) = 3);
ALTER TABLE entry ADD COLUMN original_scale INTEGER CHECK (original_scale BETWEEN 0 AND 18);

CREATE TRIGGER entry_insert BEFORE INSERT ON entry
BEGIN
  SELECT RAISE(ABORT, 'unknown kind of entry')
    WHERE NEW.kind NOT IN ('expense', 'income', 'transfer', 'refund', 'opening', 'sent', 'received', 'exchange', 'journal');
  SELECT RAISE(ABORT, 'this entry cannot have an original amount')
    WHERE (NEW.original_minor IS NULL) <> (NEW.original_currency IS NULL) OR (NEW.original_minor IS NULL) <> (NEW.original_scale IS NULL)
      OR NEW.original_minor IS NOT NULL AND (NEW.kind NOT IN ('expense', 'income', 'refund') OR NEW.reverses_id IS NOT NULL);
  SELECT RAISE(ABORT, 'a refund needs an expense') WHERE (NEW.refunds_id IS NOT NULL) <> (NEW.kind = 'refund');
  SELECT RAISE(ABORT, 'no such transaction') WHERE NEW.transaction_id <> NEW.id AND NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.transaction_id AND transaction_id = id AND space_id = NEW.space_id
      AND kind = NEW.kind AND refunds_id IS NEW.refunds_id);
  SELECT RAISE(ABORT, 'only expenses can be refunded') WHERE NEW.refunds_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.refunds_id AND transaction_id = id AND space_id = NEW.space_id AND kind = 'expense');
  SELECT RAISE(ABORT, 'a reversal belongs to the same transaction and day') WHERE NEW.reverses_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.reverses_id AND transaction_id = NEW.transaction_id AND date = NEW.date);
END;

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
      AND e.id <> OLD.id AND e.reverses_id IS NULL AND NOT EXISTS (SELECT 1 FROM entry WHERE reverses_id = e.id));
  SELECT RAISE(ABORT, 'a reversal must be the exact opposite')
    WHERE OLD.reverses_id IS NOT NULL AND (
      EXISTS (SELECT 1 FROM entry WHERE id = OLD.reverses_id AND (reverses_id IS NOT NULL OR sealed <> 1))
      OR EXISTS (SELECT position, account_id, minor, currency, scale FROM posting WHERE entry_id = OLD.reverses_id
        EXCEPT SELECT position, account_id, -minor, currency, scale FROM posting WHERE entry_id = OLD.id)
      OR EXISTS (SELECT position, account_id, -minor, currency, scale FROM posting WHERE entry_id = OLD.id
        EXCEPT SELECT position, account_id, minor, currency, scale FROM posting WHERE entry_id = OLD.reverses_id));
END;

-- One unit of base is worth units / 10^scale of quote. Only reports use rates.
-- A correction ends a rate and adds a new one, so earlier values remain known.
CREATE TABLE rate (
  id         TEXT PRIMARY KEY,
  space_id   TEXT NOT NULL REFERENCES space (id),
  date       TEXT NOT NULL CHECK (date GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]' AND date(date) IS date),
  base       TEXT NOT NULL CHECK (length(base) = 3),
  quote      TEXT NOT NULL CHECK (length(quote) = 3 AND quote <> base),
  units      INTEGER NOT NULL CHECK (units > 0),
  scale      INTEGER NOT NULL CHECK (scale BETWEEN 0 AND 12),
  source     TEXT NOT NULL CHECK (source <> ''),
  created_by TEXT NOT NULL REFERENCES person (id),
  created_at TEXT NOT NULL,
  ended_by   TEXT REFERENCES person (id),
  ended_at   TEXT,
  CHECK ((ended_by IS NULL) = (ended_at IS NULL))
) STRICT, WITHOUT ROWID;

-- One rate per day and pair, in whichever direction.
CREATE UNIQUE INDEX rate_day ON rate (space_id, min(base, quote), max(base, quote), date) WHERE ended_at IS NULL;

CREATE TRIGGER rate_update BEFORE UPDATE ON rate
WHEN OLD.ended_at IS NOT NULL OR NEW.ended_at IS NULL OR NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id
  OR NEW.date IS NOT OLD.date OR NEW.base IS NOT OLD.base OR NEW.quote IS NOT OLD.quote OR NEW.units IS NOT OLD.units
  OR NEW.scale IS NOT OLD.scale OR NEW.source IS NOT OLD.source OR NEW.created_by IS NOT OLD.created_by
  OR NEW.created_at IS NOT OLD.created_at
BEGIN SELECT RAISE(ABORT, 'a rate can only end'); END;

CREATE TRIGGER rate_no_delete BEFORE DELETE ON rate
BEGIN SELECT RAISE(ABORT, 'rates cannot be deleted'); END;
