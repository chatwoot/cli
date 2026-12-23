package config

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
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
	loginCreds   map[string]string
	v1StableRaw  *string
	legacy       map[string]string
	knownSecrets map[string]struct{}
}

func newCredentialsModel() *credentialsModel {
	return &credentialsModel{
		loginCreds:   make(map[string]string),
		legacy:       make(map[string]string),
		knownSecrets: make(map[string]struct{}),
	}
}

func drawTestAccount(t *rapid.T, label string) Account {
	base := rapid.SampledFrom([]string{
		"https://app.chatwoot.com",
		"https://app.chatwoot.com/",
		"https://OTHER.example///",
		"  https://other.example  ",
		"",
	}).Draw(t, label+"_base")
	id := rapid.IntRange(0, 3).Draw(t, label+"_id")
	uid := rapid.IntRange(0, 3).Draw(t, label+"_uid")
	name := rapid.SampledFrom([]string{"acme", "staging", ""}).Draw(t, label+"_name")
	return Account{Name: name, BaseURL: base, ID: id, UserID: uid}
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

func (m *credentialsModel) SaveV2Config(t *rapid.T) {
	n := rapid.IntRange(0, 2).Draw(t, "numAccounts")
	accounts := make([]Account, n)
	for i := range accounts {
		a := drawTestAccount(t, fmt.Sprintf("acct%d", i))
		if a.Name == "" {
			a.Name = fmt.Sprintf("acct-%d", i+1)
		}
		accounts[i] = a
	}
	def := ""
	if n > 0 && rapid.Bool().Draw(t, "hasDefault") {
		def = accounts[0].Name
	}
	cfg := &Config{Version: currentVersion, Default: def, Accounts: accounts}
	if err := Save(cfg); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load after Save: %v", err)
	}
	if loaded == nil || loaded.Version != currentVersion || loaded.Default != def || len(loaded.Accounts) != n {
		t.Fatalf("Load() = %+v, want %+v", loaded, cfg)
	}
	m.cfgOnDisk = loaded
}

func (m *credentialsModel) SaveV1ConfigAndMigrate(t *rapid.T) {
	base := rapid.SampledFrom([]string{"https://app.chatwoot.com", "https://staging.example/"}).Draw(t, "v1Base")
	accID := rapid.IntRange(1, 5).Draw(t, "v1Acc")
	uid := rapid.IntRange(0, 3).Draw(t, "v1UID")
	path, err := ConfigPath()
	if err != nil {
		t.Fatalf("ConfigPath: %v", err)
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("MkdirAll: %v", err)
	}
	v1Body := fmt.Sprintf("base_url: %s\naccount_id: %d\nuser_id: %d\n", base, accID, uid)
	if err := os.WriteFile(path, []byte(v1Body), 0o600); err != nil {
		t.Fatalf("WriteFile(v1): %v", err)
	}

	loaded, err := Load()
	if err != nil {
		t.Fatalf("Load(v1): %v", err)
	}
	if loaded == nil || !loaded.MigratedFromV1() {
		t.Fatalf("Load(v1) did not flag MigratedFromV1: %+v", loaded)
	}
	if err := Save(loaded); err != nil {
		t.Fatalf("Save(migrated): %v", err)
	}
	if _, err := os.Stat(path + ".bak"); err != nil {
		t.Fatalf("expected .bak file after migrating v1 config: %v", err)
	}
	reloaded, err := Load()
	if err != nil {
		t.Fatalf("Load(migrated): %v", err)
	}
	if reloaded == nil || reloaded.MigratedFromV1() || reloaded.Version != currentVersion {
		t.Fatalf("reloaded migrated config = %+v, want version %d", reloaded, currentVersion)
	}
	m.cfgOnDisk = reloaded
}

func (m *credentialsModel) SaveAPIKey(t *rapid.T) {
	var acct *Account
	if rapid.Bool().Draw(t, "nilAcct") {
		acct = nil
	} else {
		a := drawTestAccount(t, "saveKeyAcct")
		acct = &a
	}
	token := drawTestToken(t, "saveKeyTok")
	trimmed := strings.TrimSpace(token)
	if trimmed != "" {
		m.knownSecrets[trimmed] = struct{}{}
	}

	err := SaveAPIKey(acct, token)
	switch {
	case trimmed == "":
		if err == nil {
			t.Fatalf("SaveAPIKey(%q) succeeded, want error", token)
		}
	case acct == nil || normalizeBaseURL(acct.BaseURL) == "" || acct.UserID <= 0:
		if err == nil {
			t.Fatalf("SaveAPIKey with invalid account %+v succeeded, want error", acct)
		}
	default:
		if err != nil {
			t.Fatalf("SaveAPIKey(%+v) unexpected error: %v", acct, err)
		}
		base := normalizeBaseURL(acct.BaseURL)
		data, mErr := json.Marshal(loginCredential{BaseURL: base, UserID: acct.UserID, APIKey: trimmed})
		if mErr != nil {
			t.Fatalf("json.Marshal: %v", mErr)
		}
		m.loginCreds[loginKeyringEntry(base, acct.UserID)] = string(data)
	}
}

func (m *credentialsModel) SeedV1StableKey(t *rapid.T) {
	acct := drawTestAccount(t, "v1StableAcct")
	base := normalizeBaseURL(acct.BaseURL)
	if base == "" {
		return
	}
	tok := rapid.SampledFrom([]string{"v1-stable-777", "v1-stable-888"}).Draw(t, "v1StableTok")
	m.knownSecrets[tok] = struct{}{}
	data, err := json.Marshal(savedCredential{BaseURL: base, AccountID: acct.ID, APIKey: tok})
	if err != nil {
		t.Fatalf("json.Marshal: %v", err)
	}
	raw := string(data)
	if err := keyring.Set(keyringService, apiKeyKeyringEntry, raw); err != nil {
		t.Fatalf("keyring.Set(v1 stable): %v", err)
	}
	m.v1StableRaw = &raw
}

func (m *credentialsModel) SeedLegacyKey(t *rapid.T) {
	acct := drawTestAccount(t, "legacyAcct")
	base := normalizeBaseURL(acct.BaseURL)
	if base == "" || acct.ID <= 0 {
		return
	}
	token := rapid.SampledFrom([]string{"legacy-tok-555", "legacy-tok-666"}).Draw(t, "legacyTok")
	m.knownSecrets[token] = struct{}{}
	key := legacyCredentialKey(base, acct.ID)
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
	m.v1StableRaw = &r
}

func (m *credentialsModel) DeleteBaseURLAPIKeys(t *rapid.T) {
	base := normalizeBaseURL(drawTestAccount(t, "delBase").BaseURL)
	if base == "" {
		return
	}
	uids := rapid.SliceOfN(rapid.IntRange(1, 3), 0, 3).Draw(t, "delUIDs")
	if err := DeleteBaseURLAPIKeys(base, uids); err != nil {
		t.Fatalf("DeleteBaseURLAPIKeys: %v", err)
	}
	for _, uid := range uids {
		delete(m.loginCreds, loginKeyringEntry(base, uid))
	}
	if m.v1StableRaw != nil {
		var cred savedCredential
		if json.Unmarshal([]byte(*m.v1StableRaw), &cred) == nil && normalizeBaseURL(cred.BaseURL) == base {
			m.v1StableRaw = nil
		}
	}
}

func (m *credentialsModel) DeleteAPIKeys(t *rapid.T) {
	if err := DeleteAPIKeys(); err != nil {
		t.Fatalf("DeleteAPIKeys: %v", err)
	}
	clear(m.loginCreds)
	m.v1StableRaw = nil
	clear(m.legacy)
}

func (m *credentialsModel) Resolve(t *rapid.T) {
	var acct *Account
	switch rapid.IntRange(0, 2).Draw(t, "resolveKind") {
	case 0:
		if m.cfgOnDisk != nil && len(m.cfgOnDisk.Accounts) > 0 {
			a := m.cfgOnDisk.Accounts[0]
			acct = &a
		}
	case 1:
		acct = nil
	default:
		a := drawTestAccount(t, "resolveAcct")
		acct = &a
	}

	gotKey, gotSrc, gotErr := ResolveAPIKey(acct)

	// Reference model matching credentials.go ResolveAPIKey exactly.
	var (
		wantKey string
		wantSrc CredentialSource
		wantErr error
	)
	switch {
	case strings.TrimSpace(m.envKey) != "":
		wantKey = strings.TrimSpace(m.envKey)
		wantSrc = CredentialSourceEnvironment
	case acct == nil || normalizeBaseURL(acct.BaseURL) == "":
		wantSrc = CredentialSourceMissing
		wantErr = ErrAPIKeyNotFound
	default:
		baseURL := normalizeBaseURL(acct.BaseURL)
		found := false
		if acct.UserID > 0 {
			if stored, ok := m.loginCreds[loginKeyringEntry(baseURL, acct.UserID)]; ok {
				var cred loginCredential
				if json.Unmarshal([]byte(stored), &cred) == nil && cred.APIKey != "" &&
					cred.BaseURL == baseURL && cred.UserID == acct.UserID {
					wantKey = cred.APIKey
					wantSrc = CredentialSourceKeyring
					found = true
				}
			}
		}
		if !found {
			switch {
			case m.v1StableRaw != nil:
				parsed, err := parseSavedCredential(*m.v1StableRaw, baseURL)
				if err != nil {
					wantSrc = CredentialSourceMissing
					wantErr = ErrAPIKeyNotFound
				} else {
					if acct.UserID > 0 {
						data, _ := json.Marshal(loginCredential{BaseURL: baseURL, UserID: acct.UserID, APIKey: parsed})
						m.loginCreds[loginKeyringEntry(baseURL, acct.UserID)] = string(data)
					}
					wantKey = parsed
					wantSrc = CredentialSourceKeyring
				}
			default:
				legKey := legacyCredentialKey(baseURL, acct.ID)
				if tok, ok := m.legacy[legKey]; ok {
					if acct.UserID > 0 {
						data, _ := json.Marshal(loginCredential{BaseURL: baseURL, UserID: acct.UserID, APIKey: tok})
						m.loginCreds[loginKeyringEntry(baseURL, acct.UserID)] = string(data)
					} else {
						data, _ := json.Marshal(savedCredential{BaseURL: baseURL, AccountID: acct.ID, APIKey: tok})
						raw := string(data)
						m.v1StableRaw = &raw
					}
					delete(m.legacy, legKey)
					wantKey = tok
					wantSrc = CredentialSourceKeyring
				} else {
					wantSrc = CredentialSourceMissing
					wantErr = ErrAPIKeyNotFound
				}
			}
		}
	}

	if gotKey != wantKey || gotSrc != wantSrc || !errors.Is(gotErr, wantErr) {
		t.Fatalf("ResolveAPIKey(%+v) = (%q, %q, %v), want (%q, %q, %v)", acct, gotKey, gotSrc, gotErr, wantKey, wantSrc, wantErr)
	}
}

func (m *credentialsModel) Check(t *rapid.T) {
	// 1. Other build profile's keyring namespace must stay untouched.
	other, err := keyring.Get(testOtherProfileService, apiKeyKeyringEntry)
	if err != nil || other != "other-profile-token" {
		t.Fatalf("other profile keyring entry corrupted: val=%q err=%v", other, err)
	}

	// 2. Config file (and .bak if created) must never contain any API key and
	// must have strict permissions.
	path, err := ConfigPath()
	if err != nil {
		t.Fatalf("ConfigPath: %v", err)
	}
	for _, candidate := range []string{path, path + ".bak"} {
		info, err := os.Stat(candidate)
		if os.IsNotExist(err) {
			continue
		}
		if err != nil {
			t.Fatalf("os.Stat(%s): %v", candidate, err)
		}
		if runtime.GOOS != "windows" {
			if mode := info.Mode().Perm(); mode != 0o600 {
				t.Fatalf("%s mode = %o, want 0600", candidate, mode)
			}
			dirInfo, err := os.Stat(filepath.Dir(candidate))
			if err != nil {
				t.Fatalf("os.Stat(config dir): %v", err)
			}
			if mode := dirInfo.Mode().Perm(); mode != 0o700 {
				t.Fatalf("config dir mode = %o, want 0700", mode)
			}
		}
		data, err := os.ReadFile(candidate)
		if err != nil {
			t.Fatalf("os.ReadFile(%s): %v", candidate, err)
		}
		for secret := range m.knownSecrets {
			if bytes.Contains(data, []byte(secret)) {
				t.Fatalf("%s leaked API key %q:\n%s", candidate, secret, string(data))
			}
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
