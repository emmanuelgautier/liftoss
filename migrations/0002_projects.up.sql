CREATE TABLE projects (
    id                    uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id          uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    slug                  text NOT NULL CHECK (slug ~ '^[a-z0-9][a-z0-9._-]{0,99}$'),
    name                  text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    description           text NOT NULL DEFAULT '',
    -- Canonical https://github.com/<owner>/<repo> URL; repo_owner/repo_name
    -- are its lowercase parts, used to match GitHub API data.
    repo_url              text NOT NULL,
    repo_owner            text NOT NULL,
    repo_name             text NOT NULL,
    visibility            text NOT NULL DEFAULT 'private' CHECK (visibility IN ('private', 'public')),
    -- Random token the owner puts in .liftoss.yaml or a DNS TXT record.
    verification_token    text NOT NULL,
    verification_method   text CHECK (verification_method IN ('repo_file', 'dns_txt')),
    verification_domain   text,
    ownership_verified_at timestamptz,
    -- Telemetry is off by default per project (docs/telemetry.md).
    telemetry_enabled     boolean NOT NULL DEFAULT false,
    created_at            timestamptz NOT NULL DEFAULT now(),
    updated_at            timestamptz NOT NULL DEFAULT now(),
    UNIQUE (workspace_id, slug),
    -- Target of the composite foreign keys below: a child row can never point
    -- at another workspace's project.
    UNIQUE (id, workspace_id)
);

CREATE TABLE distributions (
    id                uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id      uuid NOT NULL,
    project_id        uuid NOT NULL,
    registry          text NOT NULL CHECK (registry IN ('github', 'npm', 'pypi', 'dockerhub', 'go')),
    identifier        text NOT NULL CHECK (length(identifier) BETWEEN 1 AND 300),
    discovered_from   text NOT NULL DEFAULT 'manual',
    confidence        real NOT NULL DEFAULT 1 CHECK (confidence BETWEEN 0 AND 1),
    enabled           boolean NOT NULL DEFAULT true,
    credential_id     uuid,
    next_collect_at   timestamptz NOT NULL DEFAULT now(),
    last_collected_at timestamptz,
    last_error        text NOT NULL DEFAULT '',
    backfilled_at     timestamptz,
    created_at        timestamptz NOT NULL DEFAULT now(),
    updated_at        timestamptz NOT NULL DEFAULT now(),
    FOREIGN KEY (project_id, workspace_id) REFERENCES projects (id, workspace_id) ON DELETE CASCADE,
    UNIQUE (project_id, registry, identifier),
    UNIQUE (id, workspace_id)
);
CREATE INDEX distributions_due_idx ON distributions (next_collect_at) WHERE enabled;
