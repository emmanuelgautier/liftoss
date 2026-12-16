// SPDX-License-Identifier: AGPL-3.0-only

package discover

import "testing"

func TestMCPServerName(t *testing.T) {
	for in, want := range map[string]string{
		`{"$schema":"https://static.modelcontextprotocol.io/schemas/2025-12-11/server.schema.json","name":"io.github.acme/widget-mcp"}`: "io.github.acme/widget-mcp",
		`{"name":"not-a-server-name"}`: "",
		`{"name":"a b/c"}`:             "",
		`{"scripts":{}}`:               "",
		`not json`:                     "",
	} {
		if got := mcpServerName([]byte(in)); got != want {
			t.Errorf("%s: got %q want %q", in, got, want)
		}
	}
}
