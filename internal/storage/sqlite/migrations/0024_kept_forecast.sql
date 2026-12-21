-- Forecasts as they were calculated on a day, to compare them later with what
-- happened. A kept forecast is never changed or calculated again; the program
-- reads the format that is written in it.
CREATE TABLE kept_forecast (
  id       TEXT PRIMARY KEY,
  space_id TEXT NOT NULL REFERENCES space (id),
  note     TEXT NOT NULL CHECK (length(note) <= 200),
  content  TEXT NOT NULL CHECK (json_valid(content) AND json_type(content) = 'object' AND length(content) <= 4194304),
  kept_by  TEXT NOT NULL REFERENCES person (id),
  kept_at  TEXT NOT NULL
) STRICT, WITHOUT ROWID;

CREATE INDEX kept_forecast_space ON kept_forecast (space_id, kept_at);
