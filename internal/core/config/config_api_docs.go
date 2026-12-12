package config

// APIDocsConfig enables the embedded, admin-only OpenAPI documentation.
// Both settings default to false. The API's authentication/authorization
// checks apply independently of the interactive client setting.
type APIDocsConfig struct {
	Enabled  bool `yaml:"enabled"`
	TryItOut bool `yaml:"try_it_out"`
}
