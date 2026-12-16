-- Notification channels and the record of events that were announced.

-- Where alerts go. The target URL (and the signing secret of a generic
-- webhook) is sealed like a credential: for Slack and Discord the URL itself
-- is the secret. `host` is kept in clear for display.
CREATE TABLE notification_channels (
    id               uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id     uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    kind             text NOT NULL CHECK (kind IN ('webhook', 'slack', 'discord')),
    name             text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    host             text NOT NULL,
    events           text[] NOT NULL,
    enabled          boolean NOT NULL DEFAULT true,
    key_id           text NOT NULL,
    wrapped_key      bytea NOT NULL,
    ciphertext       bytea NOT NULL,
    created_by       text NOT NULL DEFAULT '',
    created_at       timestamptz NOT NULL DEFAULT now(),
    last_attempt_at  timestamptz,
    last_status      text NOT NULL DEFAULT '',
    UNIQUE (workspace_id, name),
    UNIQUE (id, workspace_id)
);

-- Events that were recorded once, so they are announced once: a milestone
-- crossed, a security alert opened. `announced` is false for events recorded
-- silently (the milestones a project had already passed when it was first
-- looked at).
CREATE TABLE project_events (
    id           bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    workspace_id uuid NOT NULL,
    project_id   uuid NOT NULL,
    key          text NOT NULL,
    kind         text NOT NULL,
    title        text NOT NULL,
    detail       jsonb NOT NULL DEFAULT '{}',
    occurred_at  timestamptz NOT NULL DEFAULT now(),
    announced    boolean NOT NULL DEFAULT true,
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id) ON DELETE CASCADE,
    UNIQUE (project_id, key)
);
CREATE INDEX project_events_project_idx ON project_events (workspace_id, project_id, occurred_at DESC);
