-- Removes GitHub MCP Registry and Smithery distributions (and their collected data).
DELETE FROM distributions WHERE registry IN ('githubmcp', 'smithery');
ALTER TABLE distributions DROP CONSTRAINT distributions_registry_check;
ALTER TABLE distributions ADD CONSTRAINT distributions_registry_check
    CHECK (registry IN ('github', 'npm', 'pypi', 'dockerhub', 'go', 'ghcr', 'homebrew',
                        'crates', 'snapcraft', 'chocolatey', 'winget', 'scoop', 'mcp'));
