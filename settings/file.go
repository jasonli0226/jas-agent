package settings

import (
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
)

const (
	modelsPrefix     = "models."
	contextWindow    = ".context_window"
	providersPrefix  = "providers."
	baseURLSuffix    = ".base_url"
	apiSuffix        = ".api"
	providerReserved = "default" // the flat provider/base_url keys, as a name
)

// ModelOverride is a per-model setting.
type ModelOverride struct {
	ContextWindow int `json:"context_window"`
}

// ProviderEntry is one named provider: an endpoint that speaks Chat
// Completions. The name is what model refs address ("vllm/qwen3").
type ProviderEntry struct {
	BaseURL string `json:"base_url,omitempty"`
	API     string `json:"api,omitempty"`
}

// File is one config layer (global, project, or local JSON).
type File struct {
	Values    map[string]string        // plain settings
	Models    map[string]ModelOverride // models.<name>.*
	Providers map[string]ProviderEntry // providers.<name>.base_url and .api
}

// modelKey parses models.<name>.context_window.
func modelKey(key string) (name string, ok bool) {
	if !strings.HasPrefix(key, modelsPrefix) || !strings.HasSuffix(key, contextWindow) {
		return "", false
	}
	name = strings.TrimSuffix(strings.TrimPrefix(key, modelsPrefix), contextWindow)
	return name, name != ""
}

// providerKey parses providers.<name>.base_url and providers.<name>.api;
// field is the suffix without its dot.
func providerKey(key string) (name, field string, ok bool) {
	if !strings.HasPrefix(key, providersPrefix) {
		return "", "", false
	}
	for _, suffix := range []string{baseURLSuffix, apiSuffix} {
		if strings.HasSuffix(key, suffix) {
			name = strings.TrimSuffix(strings.TrimPrefix(key, providersPrefix), suffix)
			if ValidProviderName(name) != nil {
				return "", "", false
			}
			return name, suffix[1:], true
		}
	}
	return "", "", false
}

// providerEntryKeys lists the keys an entry stores, for warnings about
// dropped entries.
func providerEntryKeys(name string, p ProviderEntry) []string {
	var keys []string
	if p.BaseURL != "" || p.API == "" {
		keys = append(keys, providersPrefix+name+baseURLSuffix)
	}
	if p.API != "" {
		keys = append(keys, providersPrefix+name+apiSuffix)
	}
	return keys
}

// validProviderName rejects names that cannot be addressed as <name>/model:
// empty, or containing the key or ref separators.
func ValidProviderName(name string) error {
	if name == "" {
		return errors.New("provider name must not be empty")
	}
	if strings.ContainsAny(name, "./") {
		return fmt.Errorf("provider name must not contain '.' or '/': %q", name)
	}
	return nil
}

// Set validates and stores key=value, returning the updated File.
func (f File) Set(key, value string) (File, error) {
	out := f.clone()
	if name, ok := modelKey(key); ok {
		if err := positiveInt(value); err != nil {
			return f, fmt.Errorf("%s: %w", key, err)
		}
		n, _ := strconv.Atoi(value)
		out.Models[name] = ModelOverride{ContextWindow: n}
		return out, nil
	}
	if name, field, ok := providerKey(key); ok {
		validate := validURL
		if field == "api" {
			validate = ValidAPI
		}
		if err := validate(value); err != nil {
			return f, fmt.Errorf("%s: %w", key, err)
		}
		if out.Providers == nil {
			out.Providers = map[string]ProviderEntry{}
		}
		p := out.Providers[name]
		if field == "api" {
			p.API = value
		} else {
			p.BaseURL = value
		}
		out.Providers[name] = p
		return out, nil
	}
	spec, ok := LookupKey(key)
	if !ok {
		return f, unknownKey(key)
	}
	if err := spec.Validate(value); err != nil {
		return f, fmt.Errorf("%s: %w", key, err)
	}
	out.Values[key] = value
	return out, nil
}

// Unset removes key, returning the updated File.
func (f File) Unset(key string) (File, error) {
	out := f.clone()
	if name, ok := modelKey(key); ok {
		delete(out.Models, name)
		return out, nil
	}
	if name, field, ok := providerKey(key); ok {
		p := out.Providers[name]
		if field == "api" {
			p.API = ""
		} else {
			p.BaseURL = ""
		}
		if p == (ProviderEntry{}) {
			delete(out.Providers, name)
		} else {
			out.Providers[name] = p
		}
		return out, nil
	}
	if _, ok := LookupKey(key); !ok {
		if _, stored := out.Values[key]; !stored {
			return f, unknownKey(key)
		}
		// a key an older jas wrote (e.g. farm_bell): removing it still works
	}
	delete(out.Values, key)
	return out, nil
}

// Stored returns the value stored in the file for key.
func (f File) Stored(key string) (string, bool, error) {
	if name, ok := modelKey(key); ok {
		m, found := f.Models[name]
		return strconv.Itoa(m.ContextWindow), found, nil
	}
	if name, field, ok := providerKey(key); ok {
		p, found := f.Providers[name]
		if field == "api" {
			return p.API, found && p.API != "", nil
		}
		return p.BaseURL, found && (p.BaseURL != "" || p.API == ""), nil
	}
	if _, ok := LookupKey(key); !ok {
		return "", false, unknownKey(key)
	}
	v, found := f.Values[key]
	return v, found, nil
}

// ContextOverrides returns model -> context window for ContextWindow.
func (f File) ContextOverrides() map[string]int {
	out := map[string]int{}
	for n, m := range f.Models {
		out[n] = m.ContextWindow
	}
	return out
}

// ModelNames returns override names sorted.
func (f File) ModelNames() []string {
	var n []string
	for k := range f.Models {
		n = append(n, k)
	}
	sort.Strings(n)
	return n
}

func (f File) clone() File {
	out := File{Values: map[string]string{}, Models: map[string]ModelOverride{}, Providers: map[string]ProviderEntry{}}
	for k, v := range f.Values {
		out.Values[k] = v
	}
	for k, v := range f.Models {
		out.Models[k] = v
	}
	for k, v := range f.Providers {
		out.Providers[k] = v
	}
	return out
}

func unknownKey(key string) error {
	names := []string{}
	for _, k := range Keys {
		names = append(names, k.Name)
	}
	return fmt.Errorf("unknown setting %q: want one of %s, models.<name>.context_window or providers.<name>.base_url", key, strings.Join(names, ", "))
}
