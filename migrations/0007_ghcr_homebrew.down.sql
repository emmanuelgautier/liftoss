-- Removes GHCR and Homebrew distributions (and their collected data).
DELETE FROM distributions WHERE registry IN ('ghcr', 'homebrew');
ALTER TABLE distributions DROP CONSTRAINT distributions_registry_check;
ALTER TABLE distributions ADD CONSTRAINT distributions_registry_check
    CHECK (registry IN ('github', 'npm', 'pypi', 'dockerhub', 'go'));
