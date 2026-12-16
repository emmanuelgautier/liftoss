-- Credentials are envelope-encrypted (internal/secrets): a random data key
-- per credential encrypts the secret with AES-256-GCM, and the data key is
-- itself wrapped by the master key (key_id says which one). Nothing here is
-- ever returned by the API or MCP.
CREATE TABLE credentials (
    id           uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    workspace_id uuid NOT NULL REFERENCES workspaces (id) ON DELETE CASCADE,
    kind         text NOT NULL CHECK (kind IN ('github_token')),
    name         text NOT NULL CHECK (length(name) BETWEEN 1 AND 200),
    -- What the credential is documented to grant (read-only scopes only).
    scopes       text[] NOT NULL DEFAULT '{}',
    key_id       text NOT NULL,
    wrapped_key  bytea NOT NULL,
    ciphertext   bytea NOT NULL,
    created_by   text NOT NULL DEFAULT '',
    created_at   timestamptz NOT NULL DEFAULT now(),
    expires_at   timestamptz,
    last_used_at timestamptz,
    UNIQUE (id, workspace_id)
);
CREATE INDEX credentials_workspace_idx ON credentials (workspace_id);

ALTER TABLE distributions
    ADD CONSTRAINT distributions_credential_fk
    FOREIGN KEY (credential_id, workspace_id) REFERENCES credentials (id, workspace_id) ON DELETE SET NULL (credential_id);
