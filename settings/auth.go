package settings

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"regexp"
	"runtime"
	"sort"
	"strings"
)

// Provider names with built-in meaning.
const (
	ProviderOpenRouter = "openrouter"
	ProviderOllama     = "ollama"
	ProviderCustom     = "custom"

	// EnvAPIKey is the key of last resort: used only when the provider has
	// no auth.json entry and its preset key variable is unset.
	EnvAPIKey = "JAS_API_KEY"
	// EnvNoPlaintext set to 1 refuses literal keys in auth.json.
	EnvNoPlaintext = "JAS_NO_PLAINTEXT_KEYS"
)

// AuthEntry is one stored credential: a literal key or an env var name.
type AuthEntry struct {
	Key string `json:"key,omitempty"`
	Env string `json:"env,omitempty"`
}

// LoadAuth reads auth.json. A missing file is empty; a file readable by
// group or others is refused.
func LoadAuth(path string) (map[string]AuthEntry, error) {
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return map[string]AuthEntry{}, nil
	}
	if err != nil {
		return nil, err
	}
	// Windows has no unix permission bits (Go always reports 0666); the
	// file is protected by the user profile's ACL instead.
	if mode := info.Mode().Perm(); runtime.GOOS != "windows" && mode&^fileMode != 0 {
		return nil, fmt.Errorf("auth.json permissions are %04o; run chmod 600 %s", uint32(mode), path)
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	m := map[string]AuthEntry{}
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return m, nil
}

// SaveAuth writes auth.json atomically with mode 0600.
func SaveAuth(path string, m map[string]AuthEntry) error {
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	return writeAtomic(path, append(b, '\n'))
}

// OwnKey finds the key stored for provider itself: its auth.json entry (the
// $ENV reference, then the literal key), then the preset's key variable. It
// never falls back to JAS_API_KEY, which may belong to another vendor. No
// key is "" with source "none".
func OwnKey(provider string, env func(string) string, auth map[string]AuthEntry) (key string, source Source, err error) {
	e := auth[provider]
	if name := strings.TrimPrefix(e.Env, "$"); name != "" {
		if k := env(name); k != "" {
			return k, Source("auth.json $" + name), nil
		}
		if e.Key == "" {
			return "", "", fmt.Errorf("auth.json for %s refers to $%s, which is not set", provider, name)
		}
	}
	if e.Key != "" {
		return e.Key, "auth.json", nil
	}
	if name := presets[provider].KeyEnv; name != "" {
		if k := env(name); k != "" {
			return k, envSource(name), nil
		}
	}
	return "", "none", nil
}

// ResolveKey finds the API key for provider's requests: its OwnKey, then
// JAS_API_KEY. A provider's own key comes first so a JAS_API_KEY meant for
// one vendor is never sent to another that has its own. ollama needs none.
func ResolveKey(provider string, env func(string) string, auth map[string]AuthEntry) (key string, source Source, err error) {
	if key, source, err = OwnKey(provider, env, auth); err != nil || key != "" {
		return key, source, err
	}
	if k := env(EnvAPIKey); k != "" {
		return k, envSource(EnvAPIKey), nil
	}
	if KeyRequired(provider) {
		return "", "", fmt.Errorf("no API key for %s: run `jas auth add %s`, or set %s or %s", provider, provider, presets[provider].KeyEnv, EnvAPIKey)
	}
	return "", "none", nil
}

// KeyRequired reports whether provider cannot run without an API key: a
// preset that says so. ollama, custom and named endpoints may be keyless.
func KeyRequired(provider string) bool { return presets[provider].KeyRequired }

var envNameRE = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// ValidEnvName checks an --env value without echoing it (a mistyped key
// must not be printed back).
func ValidEnvName(name string) error {
	if !envNameRE.MatchString(strings.TrimPrefix(name, "$")) {
		return errors.New("invalid environment variable name (want letters, digits and underscores, e.g. OPENROUTER_API_KEY); did you paste the key itself?")
	}
	return nil
}

// CheckPlaintext is the single JAS_NO_PLAINTEXT_KEYS gate for literal keys.
func CheckPlaintext(env func(string) string) error {
	if env(EnvNoPlaintext) == "1" {
		return fmt.Errorf("%s=1: refusing to store a literal key; use `jas auth add <provider> --env NAME`", EnvNoPlaintext)
	}
	return nil
}

// AuthAdd stores an entry for provider.
func AuthAdd(path, provider string, e AuthEntry, env func(string) string) error {
	if e.Env != "" {
		if err := ValidEnvName(e.Env); err != nil {
			return err
		}
	} else if err := CheckPlaintext(env); err != nil {
		return err
	}
	m, err := LoadAuth(path)
	if err != nil {
		return err
	}
	m[provider] = e
	return SaveAuth(path, m)
}

// AuthRotate replaces the literal key of an existing provider entry.
func AuthRotate(path, provider, key string, env func(string) string) error {
	m, err := LoadAuth(path)
	if err != nil {
		return err
	}
	old, ok := m[provider]
	if !ok {
		return fmt.Errorf("no stored key for %s; use `jas auth add %s`", provider, provider)
	}
	if old.Env != "" {
		return fmt.Errorf("%s uses env reference $%s; rotate the variable instead", provider, strings.TrimPrefix(old.Env, "$"))
	}
	if err := CheckPlaintext(env); err != nil {
		return err
	}
	m[provider] = AuthEntry{Key: key}
	return SaveAuth(path, m)
}

// AuthRemove deletes a provider entry.
func AuthRemove(path, provider string) error {
	m, err := LoadAuth(path)
	if err != nil {
		return err
	}
	if _, ok := m[provider]; !ok {
		return fmt.Errorf("no stored key for %s", provider)
	}
	delete(m, provider)
	return SaveAuth(path, m)
}

// AuthList returns "name  source" lines, never key values: stored entries,
// then each preset whose key variable is set and that has no entry.
func AuthList(m map[string]AuthEntry, env func(string) string) []string {
	var names []string
	for n := range m {
		names = append(names, n)
	}
	sort.Strings(names)
	lines := make([]string, 0, len(names))
	for _, n := range names {
		src := "auth.json (stored key)"
		if v := strings.TrimPrefix(m[n].Env, "$"); v != "" {
			src = "env $" + v
		}
		lines = append(lines, n+"  "+src)
	}
	for _, n := range PresetNames() {
		if _, stored := m[n]; stored {
			continue
		}
		if v := presets[n].KeyEnv; v != "" && env(v) != "" {
			lines = append(lines, n+"  env $"+v+" (preset)")
		}
	}
	return lines
}
