package config

import (
	"fmt"
	"os"
	"sort"
)

// Config holds the key/value pairs of one or more INI files, grouped by
// section. The global section, the keys that appear before the first section
// header, is named "".
type Config struct {
	sections map[string]map[string]string
}

// Load reads the INI file at each path, in order, and returns the merged
// configuration. The keys of a file override the keys of the files before it,
// per section.
func Load(paths ...string) (Config, error) {
	cfg := Config{sections: make(map[string]map[string]string)}
	for _, name := range paths {
		data, err := os.ReadFile(name)
		if err != nil {
			return Config{}, fmt.Errorf("read %s: %w", name, err)
		}
		sections, err := parse(name, data)
		if err != nil {
			return Config{}, err
		}
		for section, keys := range sections {
			merged := cfg.sections[section]
			if merged == nil {
				merged = make(map[string]string, len(keys))
				cfg.sections[section] = merged
			}
			for k, v := range keys {
				merged[k] = v
			}
		}
	}
	return cfg, nil
}

// Get returns the value of key in section and whether the key is present.
func (c Config) Get(section, key string) (string, bool) {
	keys, ok := c.sections[section]
	if !ok {
		return "", false
	}
	value, ok := keys[key]
	return value, ok
}

// Section returns a copy of the keys of the named section. It returns nil when
// the section is unknown.
func (c Config) Section(name string) map[string]string {
	keys, ok := c.sections[name]
	if !ok {
		return nil
	}
	out := make(map[string]string, len(keys))
	for k, v := range keys {
		out[k] = v
	}
	return out
}

// Sections returns the names of every section, sorted.
func (c Config) Sections() []string {
	names := make([]string, 0, len(c.sections))
	for name := range c.sections {
		names = append(names, name)
	}
	sort.Strings(names)
	return names
}
