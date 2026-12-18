CREATE TABLE person (
  id            TEXT PRIMARY KEY,
  login_name    TEXT NOT NULL UNIQUE, -- normalized by the application
  password_hash TEXT NOT NULL,
  created_at    TEXT NOT NULL
) STRICT, WITHOUT ROWID;

CREATE TABLE session (
  token_hash   BLOB PRIMARY KEY CHECK (length(token_hash) = 32),
  person_id    TEXT NOT NULL REFERENCES person (id),
  created_at   TEXT NOT NULL,
  last_seen_at TEXT NOT NULL,
  expires_at   TEXT NOT NULL
) STRICT, WITHOUT ROWID;

CREATE INDEX session_person ON session (person_id);
