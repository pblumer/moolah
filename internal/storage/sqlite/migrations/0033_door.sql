-- Which door a session was made at: on the computer itself, or from other
-- devices (ADR-0016). It never changes, and the other door refuses it.
ALTER TABLE session ADD COLUMN door TEXT NOT NULL DEFAULT 'local' CHECK (door IN ('local', 'remote'));

CREATE TRIGGER session_door BEFORE UPDATE OF door ON session
BEGIN SELECT RAISE(ABORT, 'a session stays at its door'); END;
