-- A transaction is what a person sees. Its first entry gives it the ID; each
-- correction adds a reversal and a new entry with the same transaction_id.
DROP TRIGGER entry_seal;

ALTER TABLE entry ADD COLUMN kind TEXT NOT NULL DEFAULT 'journal'
  CHECK (kind IN ('expense', 'income', 'transfer', 'refund', 'opening', 'journal'));
ALTER TABLE entry ADD COLUMN transaction_id TEXT NOT NULL DEFAULT '';
ALTER TABLE entry ADD COLUMN refunds_id TEXT CHECK ((refunds_id IS NOT NULL) = (kind = 'refund')); -- transaction of the expense

UPDATE entry SET transaction_id = coalesce(reverses_id, id), kind = CASE WHEN EXISTS (
  SELECT 1 FROM posting p JOIN account a ON a.id = p.account_id WHERE p.entry_id = entry.id AND a.kind = 'opening')
  THEN 'opening' ELSE 'journal' END;

CREATE INDEX entry_transaction ON entry (transaction_id);
CREATE INDEX entry_refunds ON entry (refunds_id) WHERE refunds_id IS NOT NULL;

-- From now on every space has its account for opening balances from the start.
INSERT INTO account (id, space_id, kind, type, created_at)
  SELECT lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-8'
    || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))), id, 'opening', 'equity', created_at
  FROM space WHERE NOT EXISTS (SELECT 1 FROM account WHERE space_id = space.id AND kind = 'opening');

CREATE TRIGGER entry_insert BEFORE INSERT ON entry
BEGIN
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
    OR NEW.kind IS NOT OLD.kind OR NEW.transaction_id IS NOT OLD.transaction_id OR NEW.refunds_id IS NOT OLD.refunds_id;
  SELECT RAISE(ABORT, 'an entry needs two postings')
    WHERE (SELECT count(*) FROM posting WHERE entry_id = OLD.id) < 2;
  SELECT RAISE(ABORT, 'the entry does not balance')
    WHERE EXISTS (SELECT 1 FROM posting WHERE entry_id = OLD.id GROUP BY currency HAVING sum(minor) <> 0 OR min(scale) <> max(scale));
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
