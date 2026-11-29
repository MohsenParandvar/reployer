package config

import (
	"errors"
	"fmt"
	"os"
)

// Supported deployer and update policy values.
const (
	DeployerCompose = "compose"
	PolicyUpdate    = "update"
)

// DefaultIntervalSeconds is used when interval_seconds is omitted (0).
const DefaultIntervalSeconds = 60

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

// Validate checks the whole configuration and returns all problems at once,
// joined. Every problem message carries the service index and, when set,
// its name. Callers rely on interval_seconds being > 0 because
// time.NewTicker panics otherwise; Load applies DefaultIntervalSeconds
// before validating, so only non-positive explicit values fail here.
func (c *Config) Validate() error {
	var problems []error

	if c.IntervalSeconds <= 0 {
		problems = append(problems, fmt.Errorf("interval_seconds must be > 0 (got %d)", c.IntervalSeconds))
	}

	seen := make(map[string]int, len(c.Services))
	for i, s := range c.Services {
		label := fmt.Sprintf("services[%d]", i)
		if s.Name == "" {
			problems = append(problems, fmt.Errorf("%s: name must not be empty", label))
		} else {
			label = fmt.Sprintf("services[%d] (name %q)", i, s.Name)
			if first, dup := seen[s.Name]; dup {
				problems = append(problems, fmt.Errorf("%s: duplicate name, first declared at services[%d]", label, first))
			} else {
				seen[s.Name] = i
			}
		}

		if s.Deployer != DeployerCompose {
			problems = append(problems, fmt.Errorf("%s: deployer must be %q (got %q)", label, DeployerCompose, s.Deployer))
		}

		if !IsSupportedUpdatePolicy(s.Policy) {
			problems = append(problems, fmt.Errorf("%s: update_policy must be set to %q (got %q)", label, PolicyUpdate, s.Policy))
		}

		if s.Spec.File == "" {
			problems = append(problems, fmt.Errorf("%s: spec.file must not be empty", label))
		} else if _, err := os.Stat(s.Spec.File); err != nil {
			problems = append(problems, fmt.Errorf("%s: spec.file: %w", label, err))
		}
	}

	return errors.Join(problems...)
}
