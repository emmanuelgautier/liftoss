// SPDX-License-Identifier: AGPL-3.0-only

package cli

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/lint"
	"github.com/emmanuelgautier/liftoss/internal/manifest"
	"github.com/emmanuelgautier/liftoss/internal/mcptools"
)

func TestReadToolsFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "tools.json"), []byte(`{"tools":[{"name":"run"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	ls := []lint.RegistryListing{{Registry: "github", Identifier: "acme/widget"}}
	readToolsFile(dir, &manifest.MCP{ToolsFile: "tools.json"}, ls)
	if tools, _ := ls[0].Listing.Extra["mcp_tools"].([]mcptools.Tool); len(tools) != 1 {
		t.Fatalf("%+v", ls[0].Listing.Extra)
	}
	ls = []lint.RegistryListing{{Registry: "github", Identifier: "acme/widget"}}
	readToolsFile(dir, &manifest.MCP{ToolsFile: "missing.json"}, ls)
	if msg, _ := ls[0].Listing.Extra["mcp_tools_error"].(string); !strings.Contains(msg, "missing.json") {
		t.Fatalf("%+v", ls[0].Listing.Extra)
	}
}
