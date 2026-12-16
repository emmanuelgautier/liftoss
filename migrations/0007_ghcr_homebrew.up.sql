-- GHCR and Homebrew connectors (docs/connectors/ghcr.md, homebrew.md).
ALTER TABLE distributions DROP CONSTRAINT distributions_registry_check;
ALTER TABLE distributions ADD CONSTRAINT distributions_registry_check
    CHECK (registry IN ('github', 'npm', 'pypi', 'dockerhub', 'go', 'ghcr', 'homebrew'));
