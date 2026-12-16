// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"encoding/base64"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func testKey() string { return base64.StdEncoding.EncodeToString(make([]byte, 32)) }

func TestEnvKeyTransform(t *testing.T) {
	got := envKeyTransform("LIFTOSS_STORAGE__API_POOL__MAX_CONNS")
	if got != "storage.api_pool.max_conns" {
		t.Fatalf("got %q", got)
	}
}

func TestLoad_DefaultsFilesEnvLayering(t *testing.T) {
	dir := t.TempDir()
	base := filepath.Join(dir, "base.yaml")
	over := filepath.Join(dir, "over.yaml")
	if err := os.WriteFile(base, []byte("api:\n  listen_addr: 0.0.0.0:9000\nworker:\n  concurrency: 2\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(over, []byte("worker:\n  concurrency: 7\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("LIFTOSS_WORKER__POLL_INTERVAL", "42s")
	t.Setenv("LIFTOSS_AUTH__METHODS", "api_key")

	c, err := Load([]string{base, over})
	if err != nil {
		t.Fatal(err)
	}
	if c.API.ListenAddr != "0.0.0.0:9000" {
		t.Errorf("listen_addr = %q", c.API.ListenAddr)
	}
	if c.Worker.Concurrency != 7 {
		t.Errorf("later file should win, concurrency = %d", c.Worker.Concurrency)
	}
	if c.Worker.PollInterval != 42*time.Second {
		t.Errorf("env should win, poll_interval = %s", c.Worker.PollInterval)
	}
	if len(c.Auth.Methods) != 1 || c.Auth.Methods[0] != AuthMethodAPIKey {
		t.Errorf("methods = %v", c.Auth.Methods)
	}
	if c.Collectors.UserAgent != DefaultUserAgent {
		t.Errorf("default user agent not applied")
	}
	if strings.Contains(c.Collectors.UserAgent, "@") {
		t.Errorf("default user agent must not contain an email address")
	}
}

func TestValidateAPI(t *testing.T) {
	c, err := Load(nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := c.ValidateAPI(); err == nil {
		t.Fatal("expected errors with no issuer, audience, master key")
	}
	c.Auth.OIDC.IssuerURL = "https://idp.example.com"
	c.Auth.OIDC.Audience = "liftoss"
	c.API.Web.OIDCClientID = "liftoss-web"
	c.Secrets.MasterKey = testKey()
	if err := c.ValidateAPI(); err != nil {
		t.Fatalf("unexpected: %v", err)
	}
	c.API.CORSOrigins = []string{"*"}
	if err := c.ValidateAPI(); err == nil {
		t.Fatal("wildcard CORS must be rejected")
	}
}

func TestValidateSecrets(t *testing.T) {
	cases := map[string]bool{
		"":             false,
		"not-base64!!": false,
		base64.StdEncoding.EncodeToString(make([]byte, 16)): false,
		testKey(): true,
	}
	for key, ok := range cases {
		errs := SecretsConfig{Backend: "local", MasterKey: key}.validate()
		if (len(errs) == 0) != ok {
			t.Errorf("key %q: errs=%v want ok=%v", key, errs, ok)
		}
	}
}

func TestValidateWorker_PoliteInterval(t *testing.T) {
	c, _ := Load(nil)
	c.Secrets.MasterKey = testKey()
	if err := c.ValidateWorker(); err != nil {
		t.Fatalf("defaults should validate: %v", err)
	}
	c.Worker.CollectInterval = time.Minute
	if err := c.ValidateWorker(); err == nil {
		t.Fatal("expected collect_interval error")
	}
}

func TestValidatePublic(t *testing.T) {
	c, _ := Load(nil)
	if err := c.ValidatePublic(); err != nil {
		t.Fatalf("defaults should validate: %v", err)
	}
	c.Public.TrustedProxies = []string{"10.0.0.1"}
	if err := c.ValidatePublic(); err == nil {
		t.Fatal("non-CIDR proxy must be rejected")
	}
}
