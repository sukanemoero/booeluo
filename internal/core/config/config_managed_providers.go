package config

// ManagedProvidersConfig is common to the API and execution roles. Endpoint
// approval, secret authority and budget caps are deployment policy, not
// editable browser-supplied inference parameters.
type ManagedProvidersConfig struct {
	APIAIManagementConfig `yaml:",inline"`
	BudgetAccounts map[string]ManagedBudgetAccount `yaml:"budget_accounts"`
}

// ManagedBudgetAccount configures the existing native budget ledger. An
// existing account may be reused without declaring it here; provisioning
// never creates a second ledger or resets existing usage.
type ManagedBudgetAccount struct {
	CapUSD string `yaml:"cap_usd"`
	MaxAttempts int `yaml:"max_attempts"`
	MaxLogicalAttempts int `yaml:"max_logical_attempts"`
	MaxConcurrentPaid int `yaml:"max_concurrent_paid"`
}
