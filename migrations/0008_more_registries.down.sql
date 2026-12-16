-- Removes crates.io, Snapcraft, Chocolatey, winget and Scoop distributions
-- (and their collected data).
DELETE FROM distributions WHERE registry IN ('crates', 'snapcraft', 'chocolatey', 'winget', 'scoop');
ALTER TABLE distributions DROP CONSTRAINT distributions_registry_check;
ALTER TABLE distributions ADD CONSTRAINT distributions_registry_check
    CHECK (registry IN ('github', 'npm', 'pypi', 'dockerhub', 'go', 'ghcr', 'homebrew'));
