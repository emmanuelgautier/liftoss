// SPDX-License-Identifier: AGPL-3.0-only

package main

import (
	"bytes"
	"os"
	"reflect"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/config"
)

func TestEveryKeyHasDescriptionAndDefault(t *testing.T) {
	defaults := config.Defaults()
	for _, r := range walk(reflect.TypeOf(config.Root{}), "", defaults) {
		if descriptions[r.Path] == "" {
			t.Errorf("config key %s has no description in tools/gendocs", r.Path)
		}
		if _, ok := defaults[r.Path]; !ok {
			t.Errorf("config key %s has no default in internal/config", r.Path)
		}
	}
}

func TestConfigurationDocIsUpToDate(t *testing.T) {
	var buf bytes.Buffer
	if err := render(&buf); err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile("../../docs/configuration.md")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, buf.Bytes()) {
		t.Fatal("docs/configuration.md is stale: run `go run ./tools/gendocs > docs/configuration.md`")
	}
}
