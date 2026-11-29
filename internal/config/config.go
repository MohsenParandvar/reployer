package config

// Supported deployer and update policy values.
const (
	DeployerCompose = "compose"
	PolicyUpdate    = "update"
)

// IsSupportedUpdatePolicy reports whether p is a supported update policy.
// Currently only explicit "update" is supported; an empty value is not a
// policy and is rejected by validation.
func IsSupportedUpdatePolicy(p string) bool {
	return p == PolicyUpdate
}

type Spec struct {
	File string `yaml:"file"`
}

type Rollback struct {
	Enabled bool `yaml:"enabled"`
	Timeout int  `yaml:"timeout"`
}

type Service struct {
	Name     string   `yaml:"name"`
	Image    string   `yaml:"image"`
	Deployer string   `yaml:"deployer"`
	Policy   string   `yaml:"update_policy"`
	Spec     Spec     `yaml:"spec"`
	Rollback Rollback `yaml:"rollback"`
}

type Config struct {
	IntervalSeconds int       `yaml:"interval_seconds"`
	Services        []Service `yaml:"services"`
}
