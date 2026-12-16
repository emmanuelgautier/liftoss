-- Snapcraft publisher metrics credential (docs/connectors/snapcraft.md).
ALTER TABLE credentials DROP CONSTRAINT credentials_kind_check;
ALTER TABLE credentials ADD CONSTRAINT credentials_kind_check CHECK (kind IN ('github_token', 'snapcraft_login'));
