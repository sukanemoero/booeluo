package config

// APIAIManagementConfig is deployment-controlled. This opt-in enables
// only credential-free draft management, not provider traffic.
type APIAIManagementConfig struct {
	Enabled bool `yaml:"enabled"`
	Destinations []AIDestinationConfig `yaml:"destinations"`
}

type AIDestinationConfig struct {
	BaseURL string `yaml:"base_url"`
	Public bool `yaml:"public"`
	PrivateIPs []string `yaml:"private_ips"`
	AllowUnauthenticated bool `yaml:"allow_unauthenticated"`
}
