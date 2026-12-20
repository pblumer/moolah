-- The proposal that a revision was started with: its settings, the months used
-- and the reason for each line, as JSON. It stays the same when a person
-- changes the draft, so both can be compared.
CREATE TABLE budget_proposal (
  revision_id TEXT PRIMARY KEY,
  space_id    TEXT NOT NULL,
  content     TEXT NOT NULL CHECK (json_valid(content)),
  FOREIGN KEY (space_id, revision_id) REFERENCES budget_revision (space_id, id)
) STRICT, WITHOUT ROWID;

CREATE TRIGGER budget_proposal_insert BEFORE INSERT ON budget_proposal
WHEN (SELECT state FROM budget_revision WHERE id = NEW.revision_id) IS NOT 'draft'
BEGIN SELECT RAISE(ABORT, 'only drafts can change'); END;
CREATE TRIGGER budget_proposal_update BEFORE UPDATE ON budget_proposal
BEGIN SELECT RAISE(ABORT, 'a proposal stays as it was'); END;
CREATE TRIGGER budget_proposal_delete BEFORE DELETE ON budget_proposal
WHEN (SELECT state FROM budget_revision WHERE id = OLD.revision_id) IS NOT 'draft'
BEGIN SELECT RAISE(ABORT, 'only drafts can change'); END;
