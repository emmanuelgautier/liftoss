// SPDX-License-Identifier: AGPL-3.0-only

// Package mcptools reads the tool list of an MCP server (the result of the
// protocol's tools/list request) into the compact form the listing rules
// work on. liftoss never starts or calls a server: the list comes from a
// file the maintainer saved, or from a directory that already scanned it.
package mcptools

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// maxTools bounds what is kept of one list.
const maxTools = 500

// Tool is what the rules need from one tool definition.
type Tool struct {
	Name        string `json:"name"`
	Title       string `json:"title,omitempty"`
	Description string `json:"description"`
	// Hints are the tool annotations; nil means the server did not set it.
	ReadOnlyHint    *bool `json:"read_only_hint,omitempty"`
	DestructiveHint *bool `json:"destructive_hint,omitempty"`
	// Params counts the input properties, Described those with a description.
	Params    int `json:"params"`
	Described int `json:"params_described"`
	// SchemaChars is the size of the input schema as sent to the model.
	SchemaChars int `json:"schema_chars"`
}

// ErrNoTools means the document holds no tool list.
var ErrNoTools = errors.New("no tools found: expected the result of a tools/list request")

type rawTool struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
	Annotations *struct {
		Title           string `json:"title"`
		ReadOnlyHint    *bool  `json:"readOnlyHint"`
		DestructiveHint *bool  `json:"destructiveHint"`
	} `json:"annotations"`
}

// Parse reads a tools/list result: {"tools": [...]}, the JSON-RPC response
// around it ({"result": {"tools": [...]}}) or a bare array.
func Parse(b []byte) ([]Tool, error) {
	var doc struct {
		Tools  []rawTool `json:"tools"`
		Result *struct {
			Tools []rawTool `json:"tools"`
		} `json:"result"`
	}
	var raws []rawTool
	if err := json.Unmarshal(b, &doc); err == nil {
		raws = doc.Tools
		if doc.Result != nil && len(raws) == 0 {
			raws = doc.Result.Tools
		}
	} else if err := json.Unmarshal(b, &raws); err != nil {
		return nil, fmt.Errorf("tools file is not JSON: %w", err)
	}
	if len(raws) == 0 {
		return nil, ErrNoTools
	}
	if len(raws) > maxTools {
		raws = raws[:maxTools]
	}
	out := make([]Tool, 0, len(raws))
	for _, r := range raws {
		t := Tool{Name: strings.TrimSpace(r.Name), Title: r.Title, Description: strings.TrimSpace(r.Description), SchemaChars: len(r.InputSchema)}
		if r.Annotations != nil {
			t.ReadOnlyHint, t.DestructiveHint = r.Annotations.ReadOnlyHint, r.Annotations.DestructiveHint
			if t.Title == "" {
				t.Title = r.Annotations.Title
			}
		}
		t.Params, t.Described = countParams(r.InputSchema)
		out = append(out, t)
	}
	return out, nil
}

func countParams(schema json.RawMessage) (total, described int) {
	var s struct {
		Properties map[string]struct {
			Description string `json:"description"`
		} `json:"properties"`
	}
	if json.Unmarshal(schema, &s) != nil {
		return 0, 0
	}
	for _, p := range s.Properties {
		total++
		if strings.TrimSpace(p.Description) != "" {
			described++
		}
	}
	return total, described
}

// FromAny converts a stored value (a listing's extra data, after a JSON
// round trip) back to tools.
func FromAny(v any) []Tool {
	if v == nil {
		return nil
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil
	}
	var out []Tool
	if json.Unmarshal(b, &out) != nil {
		return nil
	}
	return out
}

// TokenEstimate approximates what the tool list costs in a model's context
// (name, description and input schema, at about four characters a token).
// It is an estimate, never a measured number.
func TokenEstimate(tools []Tool) int {
	n := 0
	for _, t := range tools {
		n += len(t.Name) + len(t.Description) + t.SchemaChars
	}
	return (n + 3) / 4
}
