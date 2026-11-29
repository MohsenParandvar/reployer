package config

import (
	"fmt"
	"os"

	"gopkg.in/yaml.v3"
)

// Load reads, strictly decodes and validates a configuration file.
// Unknown keys (typos) fail loudly, interval_seconds gets
// DefaultIntervalSeconds when omitted, and Validate reports every problem
// in the file at once.
func Load(configPath string) (*Config, error) {
	f, err := os.Open(configPath)
	if err != nil {
		return nil, fmt.Errorf("open config %s: %w", configPath, err)
	}
	defer f.Close()

	var conf Config
	dec := yaml.NewDecoder(f)
	dec.KnownFields(true)
	if err := dec.Decode(&conf); err != nil {
		return nil, fmt.Errorf("decode config %s: %w", configPath, err)
	}

	// time.NewTicker panics on non-positive intervals; an omitted value
	// (0) gets a sane default instead of breaking configs that only use
	// -update. Explicitly negative values are rejected by Validate.
	if conf.IntervalSeconds == 0 {
		conf.IntervalSeconds = DefaultIntervalSeconds
	}

	if err := conf.Validate(); err != nil {
		return nil, fmt.Errorf("invalid config %s: %w", configPath, err)
	}

	return &conf, nil
}
