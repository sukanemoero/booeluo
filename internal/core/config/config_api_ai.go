package config

// APIAIManagementConfig is deployment-controlled. This opt-in enables
// only credential-free draft management, not provider traffic.
type APIAIManagementConfig struct {
	Enabled bool `yaml:"enabled"`
	// CredentialKeyFile is an absolute protected base64 master-key file.
	CredentialKeyFile string `yaml:"credential_key_file"`
	Destinations []AIDestinationConfig `yaml:"destinations"`
}

type AIDestinationConfig struct {
	BaseURL string `yaml:"base_url"`
	Public bool `yaml:"public"`
	PrivateIPs []string `yaml:"private_ips"`
	AllowUnauthenticated bool `yaml:"allow_unauthenticated"`
	AllowedUpstreams []string `yaml:"allowed_upstreams"`
	AllowFreeBilling bool `yaml:"allow_free_billing"`
}
