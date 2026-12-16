-- Matrix and email channels, per-project routing, and the record of the
-- scheduled runs (digests, collection health) that already happened.
ALTER TABLE notification_channels DROP CONSTRAINT notification_channels_kind_check;
ALTER TABLE notification_channels ADD CONSTRAINT notification_channels_kind_check
    CHECK (kind IN ('webhook', 'slack', 'discord', 'matrix', 'email'));

-- Empty: the channel receives the events of every project.
ALTER TABLE notification_channels ADD COLUMN project_ids uuid[] NOT NULL DEFAULT '{}';

CREATE TABLE notification_runs (
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    key          text NOT NULL,
    ran_at       timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (workspace_id, key)
);
