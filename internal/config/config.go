package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/zalando/go-keyring"
)

const (
	KeyringService = "ocean-cli"
	DefaultBaseURL = "https://api.oceanengine.com"
)

type SecretRef struct {
	Source string `json:"source"` // "keychain"
	ID     string `json:"id"`
}

// Guardrails enforce local financial safety caps per profile.
type Guardrails struct {
	ReadOnly              bool     `json:"read_only"`
	DefaultCreateStatus   string   `json:"default_create_status"`   // default "DISABLE"
	MaxSingleBudgetCNY    float64  `json:"max_single_budget_cny"`   // default 5000
	MaxBudgetIncreasePct  float64  `json:"max_budget_increase_pct"` // default 50
	MaxBatchSize          int      `json:"max_batch_size"`          // default 20
	AllowedAdvertiserIDs  []string `json:"allowed_advertiser_ids,omitempty"`
	RateLimitQPS          float64  `json:"rate_limit_qps"` // default 8
}

func DefaultGuardrails() Guardrails {
	return Guardrails{
		ReadOnly:             false,
		DefaultCreateStatus:  "DISABLE",
		MaxSingleBudgetCNY:   5000,
		MaxBudgetIncreasePct: 50,
		MaxBatchSize:         20,
		RateLimitQPS:         8,
	}
}

type Profile struct {
	Name                   string     `json:"name"`
	AppID                  int64      `json:"app_id"`
	BaseURL                string     `json:"base_url,omitempty"`
	AppSecret              SecretRef  `json:"app_secret"`
	AccessToken            SecretRef  `json:"access_token"`
	RefreshToken           SecretRef  `json:"refresh_token"`
	AccessTokenExpiresAt   string     `json:"access_token_expires_at,omitempty"`
	RefreshTokenExpiresAt  string     `json:"refresh_token_expires_at,omitempty"`
	DefaultAdvertiserID    string     `json:"default_advertiser_id,omitempty"`
	DefaultCCAccountID     string     `json:"default_cc_account_id,omitempty"`
	Guardrails             Guardrails `json:"guardrails"`
	CreatedAt              string     `json:"created_at"`
	UpdatedAt              string     `json:"updated_at"`
}

type Config struct {
	ActiveProfile   string    `json:"active_profile"`
	PreviousProfile string    `json:"previous_profile,omitempty"`
	Profiles        []Profile `json:"profiles"`
}

func HomeDir() (string, error) {
	if custom := os.Getenv("OCEAN_CLI_HOME"); custom != "" {
		return custom, nil
	}
	h, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(h, ".ocean-cli"), nil
}

func ConfigPath() (string, error) {
	dir, err := HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.json"), nil
}

func LocksDir() (string, error) {
	dir, err := HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "locks"), nil
}

func AuditLogPath() (string, error) {
	dir, err := HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "audit.jsonl"), nil
}

func Load() (*Config, error) {
	p, err := ConfigPath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return &Config{}, nil
	}
	if err != nil {
		return nil, err
	}
	var cfg Config
	if err := json.Unmarshal(b, &cfg); err != nil {
		return nil, fmt.Errorf("parse %s: %w", p, err)
	}
	return &cfg, nil
}

func Save(cfg *Config) error {
	p, err := ConfigPath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

func (c *Config) ResolveProfile(override string) (*Profile, int, error) {
	target := override
	if target == "" {
		target = os.Getenv("OCEAN_CLI_PROFILE")
	}
	if target == "" {
		target = c.ActiveProfile
	}
	if target == "" {
		if len(c.Profiles) == 1 {
			return &c.Profiles[0], 0, nil
		}
		return nil, -1, errors.New("no active profile configured; run 'ocean profile add' first")
	}
	for i := range c.Profiles {
		if c.Profiles[i].Name == target {
			return &c.Profiles[i], i, nil
		}
	}
	return nil, -1, fmt.Errorf("profile %q not found", target)
}

func (p *Profile) EffectiveBaseURL() string {
	if p.BaseURL != "" {
		return p.BaseURL
	}
	return DefaultBaseURL
}

func (p *Profile) TokenExpiringSoon(window time.Duration) bool {
	if p.AccessTokenExpiresAt == "" {
		return true
	}
	t, err := time.Parse(time.RFC3339, p.AccessTokenExpiresAt)
	if err != nil {
		return true
	}
	return time.Until(t) < window
}

// Secret storage backed by OS Keychain (Windows Credential Manager).
// For isolated/CI tests only, set OCEAN_CLI_TEST_FILE_SECRETS=1 to store secrets
// in <OCEAN_CLI_HOME>/secrets.json (0600) instead of touching the OS Keychain.
func SetSecret(id, value string) error {
	if id == "" || value == "" {
		return errors.New("secret id and value must be non-empty")
	}
	if os.Getenv("OCEAN_CLI_TEST_FILE_SECRETS") == "1" {
		return setFileSecret(id, value)
	}
	return keyring.Set(KeyringService, id, value)
}

func GetSecret(ref SecretRef) (string, error) {
	if ref.ID == "" {
		return "", errors.New("secret reference is empty")
	}
	if os.Getenv("OCEAN_CLI_TEST_FILE_SECRETS") == "1" {
		return getFileSecret(ref.ID)
	}
	val, err := keyring.Get(KeyringService, ref.ID)
	if err != nil {
		return "", fmt.Errorf("keychain lookup %q failed: %w", ref.ID, err)
	}
	return val, nil
}

func DeleteSecret(ref SecretRef) {
	if ref.ID == "" {
		return
	}
	if os.Getenv("OCEAN_CLI_TEST_FILE_SECRETS") == "1" {
		deleteFileSecret(ref.ID)
		return
	}
	_ = keyring.Delete(KeyringService, ref.ID)
}

func secretsFilePath() (string, error) {
	dir, err := HomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "secrets.json"), nil
}

func loadFileSecrets() (map[string]string, error) {
	p, err := secretsFilePath()
	if err != nil {
		return nil, err
	}
	b, err := os.ReadFile(p)
	if errors.Is(err, os.ErrNotExist) {
		return map[string]string{}, nil
	}
	if err != nil {
		return nil, err
	}
	m := map[string]string{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, err
	}
	return m, nil
}

func saveFileSecrets(m map[string]string) error {
	p, err := secretsFilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
		return err
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(p, b, 0o600)
}

func setFileSecret(id, val string) error {
	m, err := loadFileSecrets()
	if err != nil {
		return err
	}
	m[id] = val
	return saveFileSecrets(m)
}

func getFileSecret(id string) (string, error) {
	m, err := loadFileSecrets()
	if err != nil {
		return "", err
	}
	val, ok := m[id]
	if !ok {
		return "", fmt.Errorf("secret %q not found in test store", id)
	}
	return val, nil
}

func deleteFileSecret(id string) {
	m, err := loadFileSecrets()
	if err != nil {
		return
	}
	delete(m, id)
	_ = saveFileSecrets(m)
}

func SecretKey(profileName, kind string) SecretRef {
	return SecretRef{
		Source: "keychain",
		ID:     fmt.Sprintf("%s:%s", profileName, kind),
	}
}
