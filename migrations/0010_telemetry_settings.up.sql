-- Telemetry (docs/telemetry.md). telemetry_id is the random public
-- ID in pixel, beacon and redirect URLs (never the slug, so it can be
-- rotated); it is generated the first time telemetry is turned on.
ALTER TABLE projects ADD COLUMN telemetry_id text UNIQUE CHECK (telemetry_id ~ '^[a-z2-7]{24}$');

-- Named download links (/r/<telemetry_id>/<name>): the per-project
-- allowlist of redirect targets besides the repository's release assets.
CREATE TABLE telemetry_links (
    workspace_id uuid NOT NULL,
    project_id uuid NOT NULL,
    name text NOT NULL CHECK (name ~ '^[a-z0-9][a-z0-9._-]{0,63}$'),
    target_url text NOT NULL CHECK (target_url ~ '^https://[^/@[:space:]]+(/[^[:space:]]*)?$' AND length(target_url) <= 2000),
    created_at timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id) ON DELETE CASCADE,
    PRIMARY KEY (project_id, name)
);
