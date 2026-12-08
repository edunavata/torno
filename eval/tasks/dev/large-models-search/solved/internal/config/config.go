// Package config holds the merged configuration. This copy holds only what
// cmd/torno/models.go reads.
package config

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// Config is the merged configuration.
type Config struct {
	DefaultModel string
	Providers    map[string]Provider
	Models       map[string]Model
}

// Provider is an OpenAI-compatible endpoint.
type Provider struct {
	BaseURL   string
	APIKeyEnv string
}

// Model is a named alias for a provider model id.
type Model struct {
	Provider        string
	ID              string
	Fallback        []string
	ReasoningEffort string
}

// APIKey returns the API key read from the environment variable of the provider.
func (p Provider) APIKey() (string, error) {
	if p.APIKeyEnv == "" {
		return "", errors.New("api_key_env is empty")
	}
	k := os.Getenv(p.APIKeyEnv)
	if k == "" {
		return "", fmt.Errorf("environment variable %s is not set", p.APIKeyEnv)
	}
	return k, nil
}

// Load returns the default configuration. The real package also merges the
// user and project files.
func Load(projectDir string) (*Config, error) {
	return &Config{
		DefaultModel: "default",
		Providers:    map[string]Provider{"openrouter": {BaseURL: "https://openrouter.ai/api/v1", APIKeyEnv: "OPENROUTER_API_KEY"}},
		Models:       map[string]Model{"default": {Provider: "openrouter", ID: "vendor/default"}},
	}, nil
}

// UserPath is the user config file, or "" when no home directory is known.
func UserPath() string {
	if home, err := os.UserHomeDir(); err == nil {
		return filepath.Join(home, ".config", "torno", "config.toml")
	}
	return ""
}
