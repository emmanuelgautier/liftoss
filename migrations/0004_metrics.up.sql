-- One row per fetch of a metric: the raw value as the source reported it
-- (cumulative counters such as Docker pulls stay cumulative).
CREATE TABLE snapshots (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id    uuid NOT NULL,
    distribution_id uuid NOT NULL,
    metric          text NOT NULL,
    value           bigint NOT NULL,
    fetched_at      timestamptz NOT NULL DEFAULT now(),
    quality         text NOT NULL CHECK (quality IN ('complete', 'partial', 'estimated', 'unavailable')),
    source          text NOT NULL DEFAULT 'registry' CHECK (source IN ('registry', 'ecosystems')),
    FOREIGN KEY (distribution_id, workspace_id) REFERENCES distributions (id, workspace_id) ON DELETE CASCADE
);
CREATE INDEX snapshots_series_idx ON snapshots (distribution_id, metric, fetched_at DESC);

-- Daily values. `native` rows come from APIs that publish per-day numbers
-- (npm, pypistats); `derived` rows are deltas between consecutive snapshots
-- of a cumulative counter (Docker pulls, GitHub release downloads). A native
-- value always wins over a derived one for the same day.
CREATE TABLE daily_metrics (
    workspace_id    uuid NOT NULL,
    distribution_id uuid NOT NULL,
    metric          text NOT NULL,
    day             date NOT NULL,
    value           bigint NOT NULL,
    quality         text NOT NULL CHECK (quality IN ('complete', 'partial', 'estimated', 'unavailable')),
    source          text NOT NULL CHECK (source IN ('native', 'derived')),
    updated_at      timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (distribution_id, metric, day),
    FOREIGN KEY (distribution_id, workspace_id) REFERENCES distributions (id, workspace_id) ON DELETE CASCADE
);
CREATE INDEX daily_metrics_workspace_day_idx ON daily_metrics (workspace_id, day);

-- Normalized listing metadata, stored only when it changes (content_hash).
CREATE TABLE listing_snapshots (
    id                bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id      uuid NOT NULL,
    distribution_id   uuid NOT NULL,
    fetched_at        timestamptz NOT NULL DEFAULT now(),
    content_hash      bytea NOT NULL,
    latest_version    text NOT NULL DEFAULT '',
    latest_version_at timestamptz,
    data              jsonb NOT NULL,
    FOREIGN KEY (distribution_id, workspace_id) REFERENCES distributions (id, workspace_id) ON DELETE CASCADE
);
CREATE INDEX listing_snapshots_latest_idx ON listing_snapshots (distribution_id, fetched_at DESC);

-- Timeline markers: releases (from GitHub releases and registry versions)
-- and manual annotations (blog post, talk, HN post…).
CREATE TABLE events (
    id              bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id    uuid NOT NULL,
    project_id      uuid NOT NULL,
    distribution_id uuid,
    kind            text NOT NULL CHECK (kind IN ('release', 'annotation')),
    occurred_at     timestamptz NOT NULL,
    title           text NOT NULL CHECK (length(title) BETWEEN 1 AND 300),
    version         text NOT NULL DEFAULT '',
    url             text NOT NULL DEFAULT '',
    created_by      text NOT NULL DEFAULT '',
    -- Collectors upsert release markers on (project_id, dedupe_key);
    -- annotations get a random key.
    dedupe_key      text NOT NULL,
    created_at      timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id) ON DELETE CASCADE,
    FOREIGN KEY (distribution_id, workspace_id) REFERENCES distributions (id, workspace_id) ON DELETE CASCADE,
    UNIQUE (project_id, dedupe_key)
);
CREATE INDEX events_project_time_idx ON events (project_id, occurred_at);
