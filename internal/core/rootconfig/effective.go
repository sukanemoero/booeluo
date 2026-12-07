package rootconfig

import (
	"sort"
	"strconv"
)

// EffectiveSetting is one effective top-level scalar setting and its
// provenance.
type EffectiveSetting struct {
	Value  string `yaml:"value"`
	Source Source `yaml:"source"`
}

// Effective renders every effective scalar setting Load tracks
// (CONFIGURATION.md section 7: "make config shows a safe effective view
// plus provenance... never credential bytes"). AI provider credential
// references are named by their source kind (api_key_env/api_key_file) and
// never resolved or included; see ResolveProviderSecret for the one
// explicit path that reads an actual value.
func (c *RootConfig) Effective() map[string]EffectiveSetting {
	out := make(map[string]EffectiveSetting, len(c.sources))
	for k, v := range c.sources {
		out[k] = EffectiveSetting{Value: effectiveValue(c, k), Source: v}
	}
	return out
}

// EffectiveKeys returns the keys of Effective in a stable, deterministic
// order (for rendering).
func (c *RootConfig) EffectiveKeys() []string {
	keys := make([]string, 0, len(c.sources))
	for k := range c.sources {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

func effectiveValue(c *RootConfig, key string) string {
	switch key {
	case "version":
		return strconv.Itoa(c.Version)
	case "deployment.engine":
		return string(c.Deployment.Engine)
	case "deployment.project":
		return c.Deployment.Project
	case "deployment.state_dir":
		return c.Deployment.StateDir
	case "deployment.nats":
		return string(c.Deployment.NATS)
	case "deployment.booru":
		return string(c.Deployment.Booru)
	case "server.host":
		return c.Server.Host
	case "server.port":
		return strconv.Itoa(c.Server.Port)
	case "monitoring.enabled":
		return strconv.FormatBool(c.Monitoring.Enabled)
	}
	return ""
}
