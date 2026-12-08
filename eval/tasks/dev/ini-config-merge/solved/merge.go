package config

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// Config holds the key/value pairs of one or more INI files, grouped by
// section. The global section, the keys that appear before the first section
// header, is named "". Keys are case-insensitive and keep the case of their
// first occurrence.
type Config struct {
	sections map[string]map[string]string
	// canon maps, for every section, the lower case form of a key to the key
	// as it is kept in sections.
	canon map[string]map[string]string
}

// Load reads the INI file at each path, in order, and returns the merged
// configuration. The keys of a file override the keys of the files before it,
// per section, and the keys of an included file those of the file that
// includes it.
func Load(paths ...string) (Config, error) {
	cfg := Config{
		sections: make(map[string]map[string]string),
		canon:    make(map[string]map[string]string),
	}
	for _, path := range paths {
		if err := cfg.load(path, nil); err != nil {
			return Config{}, err
		}
	}
	return cfg, nil
}

// load reads the file at path and merges it into c. stack holds the files that
// are being loaded, from the outermost one to the file that includes path; a
// file that is already in it is a cycle.
func (c *Config) load(path string, stack []string) error {
	clean := filepath.Clean(path)
	for i, seen := range stack {
		if seen != clean {
			continue
		}
		cycle := append(slices.Clone(stack[i:]), clean)
		return fmt.Errorf("include cycle: %s", strings.Join(cycle, " -> "))
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("read %s: %w", path, err)
	}
	sections, includes, err := parse(path, data)
	if err != nil {
		return err
	}
	for _, include := range includes {
		if !filepath.IsAbs(include) {
			include = filepath.Join(filepath.Dir(path), include)
		}
		if err := c.load(include, append(slices.Clone(stack), clean)); err != nil {
			return err
		}
	}
	c.merge(sections)
	return nil
}

// merge copies the sections of one file into c. The value of a key overrides
// the value of the key of the same name already there, whatever its case.
func (c *Config) merge(sections map[string]map[string]string) {
	for section, keys := range sections {
		kept := c.sections[section]
		if kept == nil {
			kept = make(map[string]string, len(keys))
			c.sections[section] = kept
		}
		canon := c.canon[section]
		if canon == nil {
			canon = make(map[string]string, len(keys))
			c.canon[section] = canon
		}
		for key, value := range keys {
			lower := strings.ToLower(key)
			name, ok := canon[lower]
			if !ok {
				name = key
				canon[lower] = key
			}
			kept[name] = value
		}
	}
}

// Get returns the value of key in section and whether the key is present. The
// key is matched without regard to case.
func (c Config) Get(section, key string) (string, bool) {
	name, ok := c.canon[section][strings.ToLower(key)]
	if !ok {
		return "", false
	}
	value, ok := c.sections[section][name]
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
