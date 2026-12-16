// SPDX-License-Identifier: AGPL-3.0-only

package discover

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/emmanuelgautier/liftoss/internal/connectors"
	"github.com/emmanuelgautier/liftoss/internal/connectors/github"
)

// maxFileSize bounds every file discovery reads.
const maxFileSize = 1 << 20

// Files reads a repository's default branch. Paths are relative to the
// repository root and use "/". A missing path is connectors.ErrNotFound.
type Files interface {
	// ListDir returns the entries of a directory ("" is the root);
	// directories end with "/".
	ListDir(ctx context.Context, path string) ([]string, error)
	ReadFile(ctx context.Context, path string) ([]byte, error)
}

// GitHubFiles reads a repository through the GitHub contents API.
type GitHubFiles struct {
	Client *github.Client
	Repo   string // owner/repo
}

// ListDir implements Files.
func (g GitHubFiles) ListDir(ctx context.Context, path string) ([]string, error) {
	entries, err := g.Client.ListDir(ctx, g.Repo, path)
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name
		if e.Type == "dir" {
			name += "/"
		}
		out = append(out, name)
	}
	return out, nil
}

// ReadFile implements Files.
func (g GitHubFiles) ReadFile(ctx context.Context, path string) ([]byte, error) {
	b, err := g.Client.ReadFile(ctx, g.Repo, path)
	if err == nil && len(b) > maxFileSize {
		return nil, errors.New(path + " is too large to read")
	}
	return b, err
}

// LocalFiles reads a checkout on disk (for `liftoss discover <path>`).
// Paths are confined to Root: symlinks and ".." cannot escape it.
type LocalFiles struct{ Root string }

func (l LocalFiles) resolve(p string) (string, error) {
	if strings.Contains(p, "..") || filepath.IsAbs(p) {
		return "", connectors.ErrNotFound
	}
	base, err := filepath.Abs(l.Root)
	if err != nil {
		return "", err
	}
	full := filepath.Join(base, filepath.FromSlash(p))
	real, err := filepath.EvalSymlinks(full)
	if err != nil {
		return "", connectors.ErrNotFound
	}
	root, err := filepath.EvalSymlinks(base)
	if err != nil {
		return "", err
	}
	if real != root && !strings.HasPrefix(real, root+string(filepath.Separator)) {
		return "", connectors.ErrNotFound
	}
	return real, nil
}

// ListDir implements Files.
func (l LocalFiles) ListDir(_ context.Context, p string) ([]string, error) {
	dir, err := l.resolve(p)
	if err != nil {
		return nil, err
	}
	entries, err := os.ReadDir(dir)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, connectors.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	out := make([]string, 0, len(entries))
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() {
			name += "/"
		}
		out = append(out, name)
	}
	return out, nil
}

// ReadFile implements Files.
func (l LocalFiles) ReadFile(_ context.Context, p string) ([]byte, error) {
	full, err := l.resolve(p)
	if err != nil {
		return nil, err
	}
	f, err := os.Open(full) //nolint:gosec // confined to Root by resolve
	if errors.Is(err, fs.ErrNotExist) {
		return nil, connectors.ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, maxFileSize+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxFileSize {
		return nil, errors.New(p + " is too large to read")
	}
	return b, nil
}

// OriginURL reads the "origin" remote URL from a checkout's .git/config,
// without running git.
func OriginURL(root string) string {
	b, err := LocalFiles{Root: root}.ReadFile(context.Background(), ".git/config")
	if err != nil {
		return ""
	}
	inOrigin := false
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			inOrigin = line == `[remote "origin"]`
			continue
		}
		if k, v, ok := strings.Cut(line, "="); inOrigin && ok && strings.TrimSpace(k) == "url" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
