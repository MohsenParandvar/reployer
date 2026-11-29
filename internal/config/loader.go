package config

import (
	"errors"
	"fmt"
	"io"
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
		if errors.Is(err, io.EOF) {
			return nil, fmt.Errorf("config %s is empty", configPath)
		}
		return nil, fmt.Errorf("decode config %s: %w", configPath, err)
	}

	// Check for a second document in the file. Decode again into a
	// throwaway yaml.Node so an extra document can never modify the loaded config.
	var extra yaml.Node
	if err := dec.Decode(&extra); !errors.Is(err, io.EOF) {
		// A second document exists.
		return nil, fmt.Errorf("config %s has multiple documents", configPath)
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
