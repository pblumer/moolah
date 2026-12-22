-- Rows an agent read in a space on a day (UTC), for the daily limit of
-- ADR-0015. Only the current day is kept.
CREATE TABLE agent_read (
  agent_id TEXT NOT NULL REFERENCES agent (id),
  space_id TEXT NOT NULL REFERENCES space (id),
  day      TEXT NOT NULL CHECK (length(day) = 10),
  rows     INTEGER NOT NULL CHECK (rows >= 0),
  PRIMARY KEY (agent_id, space_id, day)
) STRICT, WITHOUT ROWID;
