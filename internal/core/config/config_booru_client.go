package config

import "github.com/sukanemoero/booeluo/internal/core/secrets"

// Booru HTTP client settings (P1 B2). CONTRACT STUB: the resolution and
// validation below are implemented by the Booru adapter work package.
//
// resolveBooruClient applies BOOELUO_BOORU_* environment overrides to the
// client fields of b and resolves its secrets (auth API key: file > direct
// value, environment over YAML; TLS CA: file > inline), and fills defaults.
// It is called only for a role that requires DependencyBooru.
func resolveBooruClient(b *BooruConfig, r *secrets.Resolver, lookup func(string) (string, bool)) error {
	_, _, _ = b, r, lookup
	return nil
}

// validateClient validates the resolved client settings of a role that
// requires DependencyBooru.
func (b BooruConfig) validateClient() []error { return nil }
