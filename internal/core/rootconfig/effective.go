package rootconfig

import (
	"sort"
	"strconv"
)

// EffectiveSetting is one effective top-level scalar setting and its
// provenance.
type EffectiveSetting struct {
	Value  string `yaml:"value" json:"value"`
	Source Source `yaml:"source" json:"source"`
}

// Effective renders every effective scalar setting Load tracks
// (CONFIGURATION.md section 7: "make config shows a safe effective view
// plus provenance... never credential bytes"). AI provider credential
// references are named by their source kind (api_key_env/api_key_file) and
// never resolved or included; see ResolveProviderSecret for the one
// explicit path that reads an actual value.
func (c *RootConfig) Effective() map[string]EffectiveSetting {
	out := make(map[string]EffectiveSetting, len(c.sources))
	values := c.scalarValues()
	for k, v := range c.sources {
		out[k] = EffectiveSetting{Value: values[k], Source: v}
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

// Only explicitly public scalar values may be rendered. In particular,
// neither the role configuration nor provider credentials are serialized.
func (c *RootConfig) scalarValues() map[string]string {
	d := c.Deployment
	return map[string]string{
		"version":           strconv.Itoa(c.Version),
		"deployment.engine": string(d.Engine), "deployment.project": d.Project, "deployment.state_dir": d.StateDir,
		"deployment.postgres.processing": string(d.Postgres.Processing), "deployment.postgres.booru": string(d.Postgres.Booru),
		"deployment.nats": string(d.NATS), "deployment.booru": string(d.Booru),
		"deployment.provisioning.processing.mode": string(d.Provisioning.Processing.Mode), "deployment.provisioning.booru.mode": string(d.Provisioning.Booru.Mode),
		"server.host": c.Server.Host, "server.port": strconv.Itoa(c.Server.Port),
		"booru.enabled": strconv.FormatBool(c.Booru.Enabled), "ai.enabled": strconv.FormatBool(c.AI.Enabled), "monitoring.enabled": strconv.FormatBool(c.Monitoring.Enabled),
	}
}
