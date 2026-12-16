-- A daily metric split by a dimension (the Snap Store's installed base by
-- country, version, operating system and channel). daily_metrics keeps one
-- value per distribution, metric and day; a breakdown has one per key of
-- the dimension as well. Owner-only like the metric it splits: it is never
-- read by the public server.
CREATE TABLE daily_breakdowns (
    workspace_id    uuid NOT NULL,
    distribution_id uuid NOT NULL,
    metric          text NOT NULL,
    dimension       text NOT NULL CHECK (dimension IN ('country', 'version', 'os', 'channel')),
    key             text NOT NULL CHECK (length(key) BETWEEN 1 AND 200),
    day             date NOT NULL,
    value           bigint NOT NULL CHECK (value >= 0),
    quality         text NOT NULL CHECK (quality IN ('complete', 'partial', 'estimated', 'unavailable')),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (distribution_id, metric, dimension, key, day),
    FOREIGN KEY (distribution_id, workspace_id) REFERENCES distributions (id, workspace_id) ON DELETE CASCADE
);
CREATE INDEX daily_breakdowns_workspace_day_idx ON daily_breakdowns (workspace_id, day);
