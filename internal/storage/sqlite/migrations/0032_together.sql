-- Which spaces a person adds up on a page of their own, and in which currency
-- (M6.3). Without a row in together, nobody chose yet. A choice ends with the
-- membership, so joining again does not bring it back.
CREATE TABLE together (
  person_id TEXT PRIMARY KEY REFERENCES person (id),
  currency  TEXT NOT NULL CHECK (length(currency) = 3)
) STRICT, WITHOUT ROWID;

CREATE TABLE together_space (
  person_id TEXT NOT NULL REFERENCES together (person_id),
  space_id  TEXT NOT NULL,
  PRIMARY KEY (person_id, space_id),
  FOREIGN KEY (space_id, person_id) REFERENCES membership (space_id, person_id) ON DELETE CASCADE
) STRICT, WITHOUT ROWID;

CREATE INDEX together_space_membership ON together_space (space_id, person_id);
