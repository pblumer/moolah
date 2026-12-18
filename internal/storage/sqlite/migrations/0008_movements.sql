-- Movements between spaces, see ADR-0009. Kinds move from column checks to the
-- insert triggers, because a check can only change by replacing its column.
DROP TRIGGER account_fixed;
DROP TRIGGER account_insert;
DROP INDEX account_opening;
ALTER TABLE account ADD COLUMN new_kind TEXT NOT NULL DEFAULT '';
UPDATE account SET new_kind = kind;
ALTER TABLE account DROP COLUMN kind;
ALTER TABLE account RENAME COLUMN new_kind TO kind;

DROP TRIGGER entry_insert;
DROP TRIGGER entry_seal;
DROP INDEX entry_refunds;
ALTER TABLE entry ADD COLUMN new_refunds_id TEXT; -- transaction of the expense
UPDATE entry SET new_refunds_id = refunds_id;
ALTER TABLE entry DROP COLUMN refunds_id;
ALTER TABLE entry RENAME COLUMN new_refunds_id TO refunds_id;
ALTER TABLE entry ADD COLUMN new_kind TEXT NOT NULL DEFAULT '';
UPDATE entry SET new_kind = kind;
ALTER TABLE entry DROP COLUMN kind;
ALTER TABLE entry RENAME COLUMN new_kind TO kind;
CREATE INDEX entry_refunds ON entry (refunds_id) WHERE refunds_id IS NOT NULL;

-- One account for opening balances and one for movements in each space.
CREATE UNIQUE INDEX account_single ON account (space_id, kind) WHERE kind IN ('opening', 'clearing');

CREATE TRIGGER account_fixed BEFORE UPDATE OF id, space_id, type, currency, kind, parent_id ON account
BEGIN SELECT RAISE(ABORT, 'the kind and currency of an account cannot change'); END;

CREATE TRIGGER account_insert BEFORE INSERT ON account
BEGIN
  SELECT RAISE(ABORT, 'kind, type and currency do not fit') WHERE NOT CASE NEW.kind
    WHEN 'bank' THEN NEW.type = 'asset' AND NEW.currency IS NOT NULL
    WHEN 'cash' THEN NEW.type = 'asset' AND NEW.currency IS NOT NULL
    WHEN 'card' THEN NEW.type = 'liability' AND NEW.currency IS NOT NULL
    WHEN 'category' THEN NEW.type IN ('income', 'expense') AND NEW.currency IS NULL
    WHEN 'opening' THEN NEW.type = 'equity' AND NEW.currency IS NULL
    WHEN 'clearing' THEN NEW.type = 'equity' AND NEW.currency IS NULL
    ELSE 0 END;
  SELECT RAISE(ABORT, 'not a possible parent') WHERE NEW.parent_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM account WHERE id = NEW.parent_id AND space_id = NEW.space_id AND type = NEW.type
      AND kind = 'category' AND NEW.kind = 'category' AND parent_id IS NULL);
END;

INSERT INTO account (id, space_id, kind, type, created_at)
  SELECT lower(hex(randomblob(4)) || '-' || hex(randomblob(2)) || '-4' || substr(hex(randomblob(2)), 2) || '-8'
    || substr(hex(randomblob(2)), 2) || '-' || hex(randomblob(6))), id, 'clearing', 'equity', created_at FROM space;

CREATE TRIGGER entry_insert BEFORE INSERT ON entry
BEGIN
  SELECT RAISE(ABORT, 'unknown kind of entry')
    WHERE NEW.kind NOT IN ('expense', 'income', 'transfer', 'refund', 'opening', 'sent', 'received', 'journal');
  SELECT RAISE(ABORT, 'a refund needs an expense') WHERE (NEW.refunds_id IS NOT NULL) <> (NEW.kind = 'refund');
  SELECT RAISE(ABORT, 'no such transaction') WHERE NEW.transaction_id <> NEW.id AND NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.transaction_id AND transaction_id = id AND space_id = NEW.space_id
      AND kind = NEW.kind AND refunds_id IS NEW.refunds_id);
  SELECT RAISE(ABORT, 'only expenses can be refunded') WHERE NEW.refunds_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.refunds_id AND transaction_id = id AND space_id = NEW.space_id AND kind = 'expense');
  SELECT RAISE(ABORT, 'a reversal belongs to the same transaction and day') WHERE NEW.reverses_id IS NOT NULL AND NOT EXISTS (
    SELECT 1 FROM entry WHERE id = NEW.reverses_id AND transaction_id = NEW.transaction_id AND date = NEW.date);
END;

CREATE TRIGGER entry_seal BEFORE UPDATE ON entry
BEGIN
  SELECT RAISE(ABORT, 'entries cannot be changed') WHERE OLD.sealed = 1 OR NEW.sealed <> 1
    OR NEW.id IS NOT OLD.id OR NEW.space_id IS NOT OLD.space_id OR NEW.date IS NOT OLD.date
    OR NEW.reverses_id IS NOT OLD.reverses_id OR NEW.created_by IS NOT OLD.created_by OR NEW.created_at IS NOT OLD.created_at
    OR NEW.kind IS NOT OLD.kind OR NEW.transaction_id IS NOT OLD.transaction_id OR NEW.refunds_id IS NOT OLD.refunds_id;
  SELECT RAISE(ABORT, 'an entry needs two postings')
    WHERE (SELECT count(*) FROM posting WHERE entry_id = OLD.id) < 2;
  SELECT RAISE(ABORT, 'the entry does not balance')
    WHERE EXISTS (SELECT 1 FROM posting WHERE entry_id = OLD.id GROUP BY currency HAVING sum(minor) <> 0 OR min(scale) <> max(scale));
  SELECT RAISE(ABORT, 'a movement needs the clearing account, and nothing else does')
    WHERE OLD.kind <> 'journal' AND (OLD.kind IN ('sent', 'received')) <> EXISTS (
      SELECT 1 FROM posting p JOIN account a ON a.id = p.account_id WHERE p.entry_id = OLD.id AND a.kind = 'clearing');
  SELECT RAISE(ABORT, 'a transaction has only one current version')
    WHERE OLD.reverses_id IS NULL AND EXISTS (SELECT 1 FROM entry e WHERE e.transaction_id = OLD.transaction_id
      AND e.id <> OLD.id AND e.reverses_id IS NULL AND NOT EXISTS (SELECT 1 FROM entry WHERE reverses_id = e.id));
  SELECT RAISE(ABORT, 'a reversal must be the exact opposite')
    WHERE OLD.reverses_id IS NOT NULL AND (
      EXISTS (SELECT 1 FROM entry WHERE id = OLD.reverses_id AND (reverses_id IS NOT NULL OR sealed <> 1))
      OR EXISTS (SELECT position, account_id, minor, currency, scale FROM posting WHERE entry_id = OLD.reverses_id
        EXCEPT SELECT position, account_id, -minor, currency, scale FROM posting WHERE entry_id = OLD.id)
      OR EXISTS (SELECT position, account_id, -minor, currency, scale FROM posting WHERE entry_id = OLD.id
        EXCEPT SELECT position, account_id, minor, currency, scale FROM posting WHERE entry_id = OLD.reverses_id));
END;

-- Joins the two sides of a movement. It is the only place that knows both
-- spaces. A link is active while both entries are current and it has no end;
-- if only one side was reversed, the other can still see that.
CREATE TABLE movement_link (
  id          TEXT PRIMARY KEY,
  sent_id     TEXT NOT NULL REFERENCES entry (id),
  received_id TEXT NOT NULL REFERENCES entry (id),
  created_by  TEXT NOT NULL REFERENCES person (id),
  created_at  TEXT NOT NULL,
  ended_by    TEXT REFERENCES person (id),
  ended_at    TEXT,
  CHECK ((ended_by IS NULL) = (ended_at IS NULL))
) STRICT, WITHOUT ROWID;
CREATE INDEX movement_link_sent ON movement_link (sent_id);
CREATE INDEX movement_link_received ON movement_link (received_id);

CREATE TRIGGER movement_link_insert BEFORE INSERT ON movement_link
BEGIN
  SELECT RAISE(ABORT, 'a link needs two current sides in different spaces') WHERE NEW.ended_at IS NOT NULL OR NOT EXISTS (
    SELECT 1 FROM entry s JOIN entry r ON r.id = NEW.received_id WHERE s.id = NEW.sent_id
      AND s.kind = 'sent' AND r.kind = 'received' AND s.space_id <> r.space_id AND s.sealed = 1 AND r.sealed = 1
      AND s.reverses_id IS NULL AND r.reverses_id IS NULL
      AND NOT EXISTS (SELECT 1 FROM entry WHERE reverses_id IN (s.id, r.id)));
  SELECT RAISE(ABORT, 'already linked') WHERE EXISTS (
    SELECT 1 FROM movement_link l WHERE l.ended_at IS NULL AND (l.sent_id = NEW.sent_id OR l.received_id = NEW.received_id)
      AND NOT EXISTS (SELECT 1 FROM entry WHERE reverses_id IN (l.sent_id, l.received_id)));
END;

CREATE TRIGGER movement_link_update BEFORE UPDATE ON movement_link
WHEN OLD.ended_at IS NOT NULL OR NEW.ended_at IS NULL OR NEW.id IS NOT OLD.id OR NEW.sent_id IS NOT OLD.sent_id
  OR NEW.received_id IS NOT OLD.received_id OR NEW.created_by IS NOT OLD.created_by OR NEW.created_at IS NOT OLD.created_at
BEGIN SELECT RAISE(ABORT, 'a link can only end'); END;

CREATE TRIGGER movement_link_no_delete BEFORE DELETE ON movement_link
BEGIN SELECT RAISE(ABORT, 'links cannot be deleted'); END;
