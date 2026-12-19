-- Imports can come from a PDF file, too. A CHECK cannot be changed, so the
-- column is replaced.
DROP TRIGGER statement_import_update;
ALTER TABLE statement_import ADD COLUMN new_format TEXT NOT NULL DEFAULT 'csv' CHECK (new_format IN ('camt.053', 'csv', 'pdf'));
UPDATE statement_import SET new_format = format;
ALTER TABLE statement_import DROP COLUMN format;
ALTER TABLE statement_import RENAME COLUMN new_format TO format;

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
