ALTER TABLE person ADD COLUMN locale TEXT NOT NULL DEFAULT 'en';
ALTER TABLE person ADD COLUMN time_zone TEXT NOT NULL DEFAULT 'UTC';

-- Suggested for new financial spaces. Missing until somebody chose them.
CREATE TABLE instance_default (
  singleton               INTEGER PRIMARY KEY CHECK (singleton = 1),
  currency                TEXT NOT NULL CHECK (length(currency) = 3),
  fiscal_year_start_month INTEGER NOT NULL CHECK (fiscal_year_start_month BETWEEN 1 AND 12)
) STRICT;
