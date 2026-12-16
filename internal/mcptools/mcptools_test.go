// SPDX-License-Identifier: AGPL-3.0-only

package mcptools

import (
	"errors"
	"testing"
)

const list = `{"tools":[
 {"name":"search","description":"Search the widgets","inputSchema":{"type":"object","properties":{"q":{"type":"string","description":"query"},"n":{"type":"integer"}}},"annotations":{"readOnlyHint":true}},
 {"name":"run","inputSchema":{}}]}`

func TestParse(t *testing.T) {
	for name, doc := range map[string]string{
		"result":  list,
		"jsonrpc": `{"jsonrpc":"2.0","id":1,"result":` + list + `}`,
		"bare":    `[{"name":"search","description":"Search the widgets","inputSchema":{"properties":{"q":{"description":"query"},"n":{}}},"annotations":{"readOnlyHint":true}},{"name":"run"}]`,
	} {
		tools, err := Parse([]byte(doc))
		if err != nil || len(tools) != 2 {
			t.Fatalf("%s: %v %v", name, tools, err)
		}
		s := tools[0]
		if s.Name != "search" || s.Params != 2 || s.Described != 1 || s.ReadOnlyHint == nil || !*s.ReadOnlyHint || s.SchemaChars == 0 {
			t.Fatalf("%s: %+v", name, s)
		}
		if tools[1].ReadOnlyHint != nil || tools[1].Description != "" {
			t.Fatalf("%s: %+v", name, tools[1])
		}
	}
}

func TestParseErrors(t *testing.T) {
	if _, err := Parse([]byte(`{"tools":[]}`)); !errors.Is(err, ErrNoTools) {
		t.Fatal(err)
	}
	if _, err := Parse([]byte(`not json`)); err == nil {
		t.Fatal("expected an error")
	}
}

func TestFromAnyAndEstimate(t *testing.T) {
	tools, _ := Parse([]byte(list))
	back := FromAny(map[string]any{}) // wrong shape: no tools, no panic
	if back != nil {
		t.Fatal(back)
	}
	var generic any
	generic = []any{map[string]any{"name": "a", "description": "bb", "schema_chars": float64(100)}}
	got := FromAny(generic)
	if len(got) != 1 || got[0].SchemaChars != 100 {
		t.Fatalf("%+v", got)
	}
	if TokenEstimate(tools) == 0 {
		t.Fatal("estimate")
	}
}
