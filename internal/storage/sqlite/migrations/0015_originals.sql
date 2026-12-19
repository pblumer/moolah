-- Whether the files of imports are kept. The owner of a space decides.
ALTER TABLE space ADD COLUMN keep_originals INTEGER NOT NULL DEFAULT 0 CHECK (keep_originals IN (0, 1));

-- A file is stored once per space, also if several imports were made from it.
CREATE TABLE original (
  space_id    TEXT NOT NULL REFERENCES space (id),
  fingerprint BLOB NOT NULL CHECK (length(fingerprint) = 32),
  size        INTEGER NOT NULL CHECK (size > 0),
  content     BLOB NOT NULL CHECK (length(content) = size),
  PRIMARY KEY (space_id, fingerprint)
) STRICT;

CREATE TRIGGER original_insert BEFORE INSERT ON original
BEGIN
  SELECT RAISE(ABORT, 'files are not kept in this space') WHERE (SELECT keep_originals FROM space WHERE id = NEW.space_id) = 0;
  SELECT RAISE(ABORT, 'a file belongs to an import') WHERE NOT EXISTS (
    SELECT 1 FROM statement_import WHERE space_id = NEW.space_id AND fingerprint = NEW.fingerprint);
END;
CREATE TRIGGER original_update BEFORE UPDATE ON original
BEGIN
  SELECT RAISE(ABORT, 'a kept file cannot change');
END;

-- Only drafts can be deleted. Their file goes with the last of them.
CREATE TRIGGER statement_import_original AFTER DELETE ON statement_import
BEGIN
  DELETE FROM original WHERE space_id = OLD.space_id AND fingerprint = OLD.fingerprint AND NOT EXISTS (
    SELECT 1 FROM statement_import WHERE space_id = OLD.space_id AND fingerprint = OLD.fingerprint);
END;
