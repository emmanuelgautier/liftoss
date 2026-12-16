-- Invitations bridge "who to invite" (an email the inviter knows) and "who
-- joins" (an OIDC (issuer, subject) the inviter cannot know in advance). Only
-- the SHA-256 of the token is stored; the email is a hint, never matched.
CREATE TABLE invitations (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    role         text NOT NULL CHECK (role IN ('owner', 'maintainer', 'viewer')),
    email_hint   text NOT NULL DEFAULT '' CHECK (length(email_hint) <= 320),
    token_hash   bytea NOT NULL UNIQUE CHECK (length(token_hash) = 32),
    expires_at   timestamptz NOT NULL,
    created_by   text NOT NULL,
    created_at   timestamptz NOT NULL DEFAULT now(),
    accepted_at  timestamptz,
    accepted_by  text NOT NULL DEFAULT '',
    revoked_at   timestamptz
);
CREATE INDEX invitations_workspace_idx ON invitations (workspace_id, created_at DESC);
