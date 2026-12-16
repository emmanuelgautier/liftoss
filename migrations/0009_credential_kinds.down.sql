-- Removes Snapcraft logins (distributions using them fall back to public data).
DELETE FROM credentials WHERE kind = 'snapcraft_login';
ALTER TABLE credentials DROP CONSTRAINT credentials_kind_check;
ALTER TABLE credentials ADD CONSTRAINT credentials_kind_check CHECK (kind IN ('github_token'));
