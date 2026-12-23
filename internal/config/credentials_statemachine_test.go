package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/zalando/go-keyring"
	"pgregory.net/rapid"
)

const testOtherProfileService = "chatwoot-cli-other-profile"

type credentialsModel struct {
	envKey       string
	cfgOnDisk    *Config
	stableRaw    *string
	legacy       map[string]string
	knownSecrets map[string]struct{}
}

func newCredentialsModel() *credentialsModel {
	return &credentialsModel{
		legacy:       make(map[string]string),
		knownSecrets: make(map[string]struct{}),
	}
}

func drawTestConfig(t *rapid.T, label string) *Config {
	base := rapid.SampledFrom([]string{
		"https://app.chatwoot.com",
		"https://app.chatwoot.com/",
		"https://other.example///",
		"  https://other.example  ",
		"",
	}).Draw(t, label+"_base")
	acc := rapid.IntRange(0, 3).Draw(t, label+"_acc")
	uid := rapid.IntRange(0, 10).Draw(t, label+"_uid")
	return &Config{BaseURL: base, AccountID: acc, UserID: uid}
}

func drawTestToken(t *rapid.T, label string) string {
	return rapid.SampledFrom([]string{
		"tok-alpha-111",
		"tok-beta-222",
		"tok-gamma-333",
		"  tok-trimmed-444  ",
		"",
		"   ",
	}).Draw(t, label)
}

func (m *credentialsModel) SetEnvKey(t *rapid.T) {
	val := drawTestToken(t, "envKey")
	if err := os.Setenv(APIKeyEnv, val); err != nil {
		t.Fatalf("os.Setenv: %v", err)
	}
	m.envKey = val
}

func (m *credentialsModel) SaveConfig(t *rapid.T) {
	cfg := drawTestConfig(t, "saveCfg")
	if err := Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load after Save: %v", err)
	}
	if loaded == nil || *loaded != *cfg {
		t.Fatalf("Load() = %+v, want %+v", loaded, cfg)
	}
	m.cfgOnDisk = cfg
}

func (m *credentialsModel) SaveAPIKey(t *rapid.T) {
	var cfg *Config
	if rapid.Bool().Draw(t, "nilCfg") {
		cfg = nil
	} else {
		cfg = drawTestConfig(t, "saveKeyCfg")
	}
	token := drawTestToken(t, "saveKeyTok")
	trimmed := strings.TrimSpace(token)
	if trimmed != "" {
		m.knownSecrets[trimmed] = struct{}{}
	}

	err := SaveAPIKey(cfg, token)
	switch {
	case trimmed == "":
		if err == nil {
			t.Fatalf("SaveAPIKey(%q) succeeded, want error", token)
		}
	case cfg == nil || !cfg.IsValid():
		if err == nil {
			t.Fatalf("SaveAPIKey with invalid config %+v succeeded, want error", cfg)
		}
	default:
		if err != nil {
			t.Fatalf("SaveAPIKey(%+v) unexpected error: %v", cfg, err)
		}
		data, mErr := json.Marshal(savedCredential{
			BaseURL:   normalizeBaseURL(cfg.BaseURL),
			AccountID: cfg.AccountID,
			APIKey:    trimmed,
		})
		if mErr != nil {
			t.Fatalf("json.Marshal: %v", mErr)
		}
		raw := string(data)
		m.stableRaw = &raw
	}
}

func (m *credentialsModel) SeedLegacyKey(t *rapid.T) {
	cfg := drawTestConfig(t, "legacyCfg")
	if !cfg.IsValid() {
		return
	}
	token := rapid.SampledFrom([]string{"legacy-tok-555", "legacy-tok-666"}).Draw(t, "legacyTok")
	m.knownSecrets[token] = struct{}{}
	key := legacyCredentialKey(cfg)
	if err := keyring.Set(keyringService, key, token); err != nil {
		t.Fatalf("keyring.Set(legacy): %v", err)
	}
	m.legacy[key] = token
}

func (m *credentialsModel) CorruptStableKey(t *rapid.T) {
	const raw = "corrupt-raw"
	if err := keyring.Set(keyringService, apiKeyKeyringEntry, raw); err != nil {
		t.Fatalf("keyring.Set(corrupt): %v", err)
	}
	r := raw
	m.stableRaw = &r
}

func (m *credentialsModel) DeleteAPIKey(t *rapid.T) {
	if err := DeleteAPIKey(m.cfgOnDisk); err != nil {
		t.Fatalf("DeleteAPIKey: %v", err)
	}
	m.stableRaw = nil
	clear(m.legacy)
}

func (m *credentialsModel) Resolve(t *rapid.T) {
	var cfg *Config
	switch rapid.IntRange(0, 2).Draw(t, "resolveCfgKind") {
	case 0:
		cfg = m.cfgOnDisk
	case 1:
		cfg = nil
	default:
		cfg = drawTestConfig(t, "resolveCfg")
	}

	gotKey, gotSrc, gotErr := ResolveAPIKey(cfg)

	// Reference model.
	var (
		wantKey string
		wantSrc CredentialSource
		wantErr error
	)
	switch {
	case strings.TrimSpace(m.envKey) != "":
		wantKey = strings.TrimSpace(m.envKey)
		wantSrc = CredentialSourceEnvironment
	case cfg == nil || !cfg.IsValid():
		wantSrc = CredentialSourceMissing
		wantErr = ErrAPIKeyNotFound
	case m.stableRaw != nil:
		parsed, err := parseSavedCredential(*m.stableRaw, cfg)
		if err != nil {
			wantSrc = CredentialSourceMissing
			wantErr = ErrAPIKeyNotFound
		} else {
			wantKey = parsed
			wantSrc = CredentialSourceKeyring
		}
	default:
		legKey := legacyCredentialKey(cfg)
		if tok, ok := m.legacy[legKey]; ok {
			wantKey = tok
			wantSrc = CredentialSourceKeyring
			// Legacy migration replaces stable entry and deletes legacy entry.
			data, mErr := json.Marshal(savedCredential{
				BaseURL:   normalizeBaseURL(cfg.BaseURL),
				AccountID: cfg.AccountID,
				APIKey:    tok,
			})
			if mErr != nil {
				t.Fatalf("json.Marshal: %v", mErr)
			}
			raw := string(data)
			m.stableRaw = &raw
			delete(m.legacy, legKey)
		} else {
			wantSrc = CredentialSourceMissing
			wantErr = ErrAPIKeyNotFound
		}
	}

	if gotKey != wantKey || gotSrc != wantSrc || !errors.Is(gotErr, wantErr) {
		t.Fatalf("ResolveAPIKey(%+v) = (%q, %q, %v), want (%q, %q, %v)", cfg, gotKey, gotSrc, gotErr, wantKey, wantSrc, wantErr)
	}
}

func (m *credentialsModel) Check(t *rapid.T) {
	// 1. Other build profile's keyring namespace must stay untouched.
	other, err := keyring.Get(testOtherProfileService, apiKeyKeyringEntry)
	if err != nil || other != "other-profile-token" {
		t.Fatalf("other profile keyring entry corrupted: val=%q err=%v", other, err)
	}

	// 2. Config file on disk must never contain any API key and must have strict perms.
	path, err := ConfigPath()
	if err != nil {
		t.Fatalf("ConfigPath: %v", err)
	}
	info, err := os.Stat(path)
	if os.IsNotExist(err) {
		return
	}
	if err != nil {
		t.Fatalf("os.Stat(%s): %v", path, err)
	}
	if runtime.GOOS != "windows" {
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("config file mode = %o, want 0600", mode)
		}
		dirInfo, err := os.Stat(filepath.Dir(path))
		if err != nil {
			t.Fatalf("os.Stat(config dir): %v", err)
		}
		if mode := dirInfo.Mode().Perm(); mode != 0o700 {
			t.Fatalf("config dir mode = %o, want 0700", mode)
		}
	}
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("os.ReadFile(%s): %v", path, err)
	}
	for secret := range m.knownSecrets {
		if bytes.Contains(data, []byte(secret)) {
			t.Fatalf("config file leaked API key %q:\n%s", secret, string(data))
		}
	}
}

func TestCredentialsStateMachine(t *testing.T) {
	// Ensure outer test restores env vars after rapid finishes.
	t.Setenv("HOME", os.Getenv("HOME"))
	t.Setenv("USERPROFILE", os.Getenv("USERPROFILE"))
	t.Setenv(APIKeyEnv, os.Getenv(APIKeyEnv))

	rapid.Check(t, func(t *rapid.T) {
		tmpHome, err := os.MkdirTemp("", "chatwoot-cred-sm-*")
		if err != nil {
			t.Fatalf("os.MkdirTemp: %v", err)
		}
		defer func() { _ = os.RemoveAll(tmpHome) }()

		if err := os.Setenv("HOME", tmpHome); err != nil {
			t.Fatalf("os.Setenv(HOME): %v", err)
		}
		if err := os.Setenv("USERPROFILE", tmpHome); err != nil {
			t.Fatalf("os.Setenv(USERPROFILE): %v", err)
		}
		if err := os.Setenv(APIKeyEnv, ""); err != nil {
			t.Fatalf("os.Setenv(%s): %v", APIKeyEnv, err)
		}

		keyring.MockInit()
		if err := keyring.DeleteAll(keyringService); err != nil {
			t.Fatalf("DeleteAll: %v", err)
		}
		if err := keyring.Set(testOtherProfileService, apiKeyKeyringEntry, "other-profile-token"); err != nil {
			t.Fatalf("seed other profile: %v", err)
		}

		sm := newCredentialsModel()
		t.Repeat(rapid.StateMachineActions(sm))
	})
}
