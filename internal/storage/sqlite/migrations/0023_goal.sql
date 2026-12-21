-- Saving goals. A goal counts the whole balance of one account or amounts
-- assigned by hand. Nothing here is a transaction or changes a balance.
CREATE TABLE goal (
  id         TEXT PRIMARY KEY,
  space_id   TEXT NOT NULL REFERENCES space (id),
  name       TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 64),
  minor      INTEGER NOT NULL CHECK (minor BETWEEN 1 AND 1000000000000000),
  currency   TEXT NOT NULL CHECK (length(currency) = 3),
  scale      INTEGER NOT NULL CHECK (scale BETWEEN 0 AND 18),
  due        TEXT CHECK (due GLOB '[0-9][0-9][0-9][0-9]-[0-9][0-9]-[0-9][0-9]' AND date(due) IS due),
  account_id TEXT, -- the whole balance counts; NULL for amounts by hand
  version    INTEGER NOT NULL DEFAULT 1,
  changed_by TEXT NOT NULL REFERENCES person (id),
  changed_at TEXT NOT NULL,
  UNIQUE (space_id, id),
  FOREIGN KEY (space_id, account_id) REFERENCES account (space_id, id)
) STRICT, WITHOUT ROWID;

-- An account counts as a whole for one goal at most.
CREATE UNIQUE INDEX goal_whole ON goal (space_id, account_id) WHERE account_id IS NOT NULL;

-- Amounts of accounts that a person assigned to a goal.
CREATE TABLE goal_part (
  space_id   TEXT NOT NULL,
  goal_id    TEXT NOT NULL,
  account_id TEXT NOT NULL,
  minor      INTEGER NOT NULL CHECK (minor BETWEEN 1 AND 1000000000000000),
  PRIMARY KEY (goal_id, account_id),
  FOREIGN KEY (space_id, goal_id) REFERENCES goal (space_id, id),
  FOREIGN KEY (space_id, account_id) REFERENCES account (space_id, id)
) STRICT, WITHOUT ROWID;

CREATE INDEX goal_part_account ON goal_part (space_id, account_id);
