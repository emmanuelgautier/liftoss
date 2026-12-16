-- Telemetry is stored only as pre-aggregated daily counters, never as raw
-- events (docs/telemetry.md). dim_key = '' and dim_value = ''
-- is the total; other rows are breakdowns (country, source, referrer host…)
-- that the UI only shows above a minimum count.
CREATE TABLE telemetry_daily (
    workspace_id uuid NOT NULL,
    project_id   uuid NOT NULL,
    kind         text NOT NULL CHECK (kind IN ('pixel', 'beacon', 'redirect')),
    day          date NOT NULL,
    dim_key      text NOT NULL DEFAULT '',
    dim_value    text NOT NULL DEFAULT '',
    count        bigint NOT NULL DEFAULT 0 CHECK (count >= 0),
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id) ON DELETE CASCADE,
    PRIMARY KEY (project_id, kind, day, dim_key, dim_value)
);
