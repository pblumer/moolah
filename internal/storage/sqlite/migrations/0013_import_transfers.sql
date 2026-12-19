-- Payments between own accounts, see ADR-0011. The statement that comes first
-- may show one as an expense or income. Once the other side is known, it becomes
-- a transfer, by a reversal and a new version like every correction.
DROP TRIGGER entry_insert;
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
      AND refunds_id IS NEW.refunds_id
      AND (kind = NEW.kind OR kind IN ('expense', 'income') AND NEW.kind = 'transfer'));
  SELECT RAISE(ABORT, 'only expenses can be refunded') WHERE NEW.refunds_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.refunds_id AND transaction_id = id AND space_id = NEW.space_id AND kind = 'expense');
  SELECT RAISE(ABORT, 'a reversal belongs to the same transaction and day') WHERE NEW.reverses_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.reverses_id AND transaction_id = NEW.transaction_id AND date = NEW.date);
END;

-- The other account if a row is booked as a transfer.
ALTER TABLE statement_row ADD COLUMN transfer_id TEXT REFERENCES account (id);
-- The version that turned a transaction of another account into a transfer, and
-- the one that turned it back when the import was undone.
ALTER TABLE statement_row ADD COLUMN merged_id TEXT REFERENCES entry (id);
ALTER TABLE statement_row ADD COLUMN restored_id TEXT REFERENCES entry (id);

CREATE TRIGGER statement_row_new_transfer BEFORE INSERT ON statement_row
WHEN NEW.transfer_id IS NOT NULL OR NEW.merged_id IS NOT NULL OR NEW.restored_id IS NOT NULL
BEGIN SELECT RAISE(ABORT, 'a new row has no result'); END;

CREATE TRIGGER statement_row_transfer BEFORE UPDATE ON statement_row
WHEN NEW.transfer_id IS NOT OLD.transfer_id OR NEW.merged_id IS NOT OLD.merged_id OR NEW.restored_id IS NOT OLD.restored_id
  OR NEW.transfer_id IS NOT NULL AND NEW.action IS NOT OLD.action
BEGIN
  SELECT RAISE(ABORT, 'only drafts can change') WHERE (NEW.transfer_id IS NOT OLD.transfer_id OR NEW.merged_id IS NOT OLD.merged_id)
    AND (SELECT state FROM statement_import WHERE id = OLD.import_id) <> 'draft';
  SELECT RAISE(ABORT, 'a transfer needs another own account') WHERE NEW.transfer_id IS NOT NULL
    AND (NEW.action <> 'book' OR NEW.transfer_id = NEW.account_id OR NOT EXISTS (
      SELECT 1 FROM account WHERE id = NEW.transfer_id AND space_id = NEW.space_id AND kind IN ('bank', 'cash', 'card')
        AND currency = NEW.currency));
  SELECT RAISE(ABORT, 'only an existing transaction can become a transfer') WHERE NEW.merged_id IS NOT NULL
    AND (NEW.created = 1 OR NOT EXISTS (
      SELECT 1 FROM entry WHERE id = NEW.merged_id AND transaction_id = NEW.transaction_id AND kind = 'transfer' AND reverses_id IS NULL));
  SELECT RAISE(ABORT, 'only a released line can be restored') WHERE NEW.restored_id IS NOT OLD.restored_id
    AND (OLD.restored_id IS NOT NULL OR OLD.merged_id IS NULL OR NEW.released = 0 OR NOT EXISTS (
      SELECT 1 FROM entry WHERE id = NEW.restored_id AND transaction_id = OLD.transaction_id AND reverses_id IS NULL));
END;
