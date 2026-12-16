-- What a maintainer decided about an item of a project's reach checklist:
-- done by hand, or not applicable. Items that liftoss checks by itself
-- (findings) keep their state in findings.
CREATE TABLE reach_state (
    workspace_id uuid        NOT NULL,
    project_id   uuid        NOT NULL,
    item_key     text        NOT NULL CHECK (length(item_key) BETWEEN 1 AND 200),
    status       text        NOT NULL CHECK (status IN ('done', 'dismissed')),
    note         text        NOT NULL DEFAULT '' CHECK (length(note) <= 500),
    updated_by   text        NOT NULL,
    updated_at   timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (project_id, item_key),
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id) ON DELETE CASCADE
);
CREATE INDEX reach_state_workspace_idx ON reach_state (workspace_id, project_id);
