-- Bookings of an agent in a space on a day (UTC), for the daily limit of its
-- grant (ADR-0015). Counted in the transaction of the booking; only the
-- current day is kept.
CREATE TABLE agent_booking (
  agent_id TEXT NOT NULL REFERENCES agent (id),
  space_id TEXT NOT NULL REFERENCES space (id),
  day      TEXT NOT NULL CHECK (length(day) = 10),
  bookings INTEGER NOT NULL CHECK (bookings > 0),
  PRIMARY KEY (agent_id, space_id, day)
) STRICT, WITHOUT ROWID;
