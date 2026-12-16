// SPDX-License-Identifier: AGPL-3.0-only

package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/go-viper/mapstructure/v2"
	"github.com/knadh/koanf/parsers/yaml"
	"github.com/knadh/koanf/providers/confmap"
	"github.com/knadh/koanf/providers/env"
	"github.com/knadh/koanf/providers/file"
	"github.com/knadh/koanf/v2"
)

// EnvPrefix is the prefix of every environment variable liftoss reads.
const EnvPrefix = "LIFTOSS_"

// envKeyTransform maps LIFTOSS_STORAGE__API_POOL__MAX_CONNS to
// storage.api_pool.max_conns: "__" becomes the "." nesting delimiter, a single
// "_" stays literal (many keys contain underscores), and the whole thing is
// lowercased.
func envKeyTransform(s string) string {
	trimmed := strings.TrimPrefix(s, EnvPrefix)
	dotted := strings.ReplaceAll(trimmed, "__", ".")
	return strings.ToLower(dotted)
}

// decodeHook lets koanf.Unmarshal populate time.Duration fields from strings
// like "24h", and list fields from a comma-separated env var such as
// LIFTOSS_AUTH__METHODS=api_key,oidc.
func decodeHook() mapstructure.DecodeHookFunc {
	return mapstructure.ComposeDecodeHookFunc(
		mapstructure.StringToTimeDurationHookFunc(),
		mapstructure.StringToWeakSliceHookFunc(","),
	)
}

// loadInto layers defaults -> zero or more YAML files, in the order given
// (each one merges over the last) -> environment variables (highest
// precedence) into dst. `liftoss serve api -c base.yaml -c prod.yaml` layers
// prod.yaml over base.yaml.
func loadInto(paths []string, defaults map[string]any, dst any) error {
	k := koanf.New(".")

	if err := k.Load(confmap.Provider(defaults, "."), nil); err != nil {
		return fmt.Errorf("config: load defaults: %w", err)
	}

	for _, path := range paths {
		if path == "" {
			continue
		}
		if err := k.Load(file.Provider(path), yaml.Parser()); err != nil {
			return fmt.Errorf("config: load file %s: %w", path, err)
		}
	}

	if err := k.Load(env.Provider(EnvPrefix, ".", envKeyTransform), nil); err != nil {
		return fmt.Errorf("config: load env: %w", err)
	}

	if err := k.UnmarshalWithConf("", dst, koanf.UnmarshalConf{
		Tag: "koanf",
		DecoderConfig: &mapstructure.DecoderConfig{
			Result:           dst,
			WeaklyTypedInput: true,
			DecodeHook:       decodeHook(),
			TagName:          "koanf",
		},
	}); err != nil {
		return fmt.Errorf("config: unmarshal: %w", err)
	}

	return nil
}

// Load reads the single liftoss configuration document (the same file(s) for
// every subcommand) plus env var overrides. paths may be empty to rely on
// defaults and env only. Callers validate only the sections their subcommand
// needs (see the Validate* methods on Root).
func Load(paths []string) (*Root, error) {
	var c Root
	if err := loadInto(paths, defaults(), &c); err != nil {
		return nil, err
	}
	return &c, nil
}

// Defaults exposes the defaults for tooling (tools/gendocs), so the documented
// defaults can never drift from what Load uses.
func Defaults() map[string]any { return defaults() }

func joinErrors(msgs []string) error {
	if len(msgs) == 0 {
		return nil
	}
	errs := make([]error, len(msgs))
	for i, m := range msgs {
		errs[i] = errors.New(m)
	}
	return fmt.Errorf("config: %d validation error(s):\n%w", len(errs), errors.Join(errs...))
}
