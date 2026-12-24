-- Regular backups. The row exists once the administrator has chosen a folder.
-- A restored instance starts without it, so that two copies of an instance
-- never look after the same files.
CREATE TABLE backup_plan (
  singleton    INTEGER PRIMARY KEY CHECK (singleton = 1),
  folder       TEXT NOT NULL CHECK (folder <> ''),
  days         INTEGER NOT NULL CHECK (days IN (0, 1, 7, 30)), -- 0: only when somebody asks
  keep         INTEGER NOT NULL CHECK (keep BETWEEN 1 AND 365),
  succeeded_at TEXT, -- in this folder
  failed_at    TEXT, -- since then
  failure      TEXT CHECK (failure <> ''),
  CHECK ((failed_at IS NULL) = (failure IS NULL))
) STRICT;

-- The files this instance wrote; it never removes any other. A row without
-- made_at belongs to a backup that is running or was interrupted.
CREATE TABLE backup_file (
  folder     TEXT NOT NULL,
  name       TEXT NOT NULL,
  started_at TEXT NOT NULL,
  made_at    TEXT,
  size       INTEGER,
  PRIMARY KEY (folder, name),
  CHECK ((made_at IS NULL) = (size IS NULL))
) STRICT, WITHOUT ROWID;
