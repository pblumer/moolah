-- A language model on this computer that may suggest categories (M5.7,
-- ADR-0015). The owner of a space decides; without a row it is off.
CREATE TABLE space_model (
  space_id TEXT PRIMARY KEY REFERENCES space (id),
  address  TEXT NOT NULL CHECK (address LIKE 'http://127.0.0.1:%' AND length(address) <= 64),
  name     TEXT NOT NULL CHECK (length(name) BETWEEN 1 AND 128)
) STRICT, WITHOUT ROWID;
