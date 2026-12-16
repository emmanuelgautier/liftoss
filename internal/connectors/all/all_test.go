// SPDX-License-Identifier: AGPL-3.0-only

package all

import (
	"log/slog"
	"testing"

	"github.com/emmanuelgautier/liftoss/internal/config"
	"github.com/emmanuelgautier/liftoss/internal/connectors"
)

func TestEveryRegistryHasAConnector(t *testing.T) {
	cfg, err := config.Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	s := New(cfg.Collectors, slog.New(slog.DiscardHandler))
	for _, r := range connectors.Supported() {
		c := s.Get(r)
		if c == nil || c.Registry() != r {
			t.Errorf("%s: %v", r, c)
		}
	}
	if (&Set{}).Get(connectors.NPM) != nil {
		t.Fatal("an unset client must be a plain nil")
	}
}
