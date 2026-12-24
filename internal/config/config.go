package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

type Config struct {
	API   APIConfig   `toml:"api"`
	Chunk ChunkConfig `toml:"chunk"`
	Paste PasteConfig `toml:"paste"`
}

type APIConfig struct {
	BaseURL         string `toml:"base_url"`
	Model           string `toml:"model"`
	APIKeyEnv       string `toml:"api_key_env"`
	ReasoningEffort string `toml:"reasoning_effort"`
	TimeoutSec      int    `toml:"timeout_sec"`
}

type ChunkConfig struct {
	ThresholdChars int `toml:"threshold_chars"`
	MaxChars       int `toml:"max_chars"`
}

type PasteConfig struct {
	CopyTimeoutMs  int `toml:"copy_timeout_ms"`
	RestoreDelayMs int `toml:"restore_delay_ms"`
}

func DefaultConfig() Config {
	return Config{
		API: APIConfig{
			BaseURL:         "https://api.openai.com/v1",
			Model:           "gpt-4o-mini",
			APIKeyEnv:       "OPENAI_API_KEY",
			ReasoningEffort: "low",
			TimeoutSec:      45,
		},
		Chunk: ChunkConfig{
			ThresholdChars: 1500,
			MaxChars:       1000,
		},
		Paste: PasteConfig{
			CopyTimeoutMs:  150,
			RestoreDelayMs: 180,
		},
	}
}

func DefaultPath() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(base, "hone", "config.toml"), nil
}

func Load(path string) (Config, error) {
	cfg := DefaultConfig()
	data, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return cfg, Validate(cfg)
		}
		return Config{}, fmt.Errorf("read config %s: %w", path, err)
	}
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return Config{}, fmt.Errorf("parse config %s: %w", path, err)
	}
	if err := Validate(cfg); err != nil {
		return Config{}, err
	}
	return cfg, nil
}

func Validate(cfg Config) error {
	parsed, err := url.Parse(strings.TrimSpace(cfg.API.BaseURL))
	if err != nil || parsed.Host == "" || (parsed.Scheme != "http" && parsed.Scheme != "https") {
		return fmt.Errorf("invalid api.base_url: %q", cfg.API.BaseURL)
	}
	if strings.TrimSpace(cfg.API.Model) == "" {
		return errors.New("api.model must not be empty")
	}
	if cfg.API.TimeoutSec <= 0 {
		return fmt.Errorf("api.timeout_sec must be positive, got %d", cfg.API.TimeoutSec)
	}
	if cfg.Chunk.ThresholdChars <= 0 {
		return fmt.Errorf("chunk.threshold_chars must be positive, got %d", cfg.Chunk.ThresholdChars)
	}
	if cfg.Chunk.MaxChars <= 0 {
		return fmt.Errorf("chunk.max_chars must be positive, got %d", cfg.Chunk.MaxChars)
	}
	if cfg.Paste.CopyTimeoutMs <= 0 {
		return fmt.Errorf("paste.copy_timeout_ms must be positive, got %d", cfg.Paste.CopyTimeoutMs)
	}
	if cfg.Paste.RestoreDelayMs < 0 {
		return fmt.Errorf("paste.restore_delay_ms must be non-negative, got %d", cfg.Paste.RestoreDelayMs)
	}
	return nil
}

func ResolveAPIKey(api APIConfig) (string, error) {
	envName := strings.TrimSpace(api.APIKeyEnv)
	if envName == "" {
		return "", nil
	}
	val := strings.TrimSpace(os.Getenv(envName))
	if val == "" {
		return "", fmt.Errorf("missing API key env var: %s", envName)
	}
	return val, nil
}
