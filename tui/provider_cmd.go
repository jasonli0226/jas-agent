package tui

import (
	"fmt"
	"strings"
	"unicode"

	tea "charm.land/bubbletea/v2"
)

// customProviderValue is the "+ add custom endpoint" row's value; the NUL byte
// keeps it from colliding with a provider name.
const customProviderValue = "\x00custom"

// secretInCommand reports whether text is a /provider command that may hold a
// key: more words than a name. Such a line is kept out of the input history.
func secretInCommand(text string) bool {
	name, arg, _ := parseCommand(text)
	return name == "provider" && strings.ContainsFunc(arg, unicode.IsSpace)
}

// cmdProvider opens the provider picker, or goes straight to a named one.
func (m *Model) cmdProvider(arg string) tea.Cmd {
	if strings.ContainsFunc(arg, unicode.IsSpace) {
		return m.print(errStyle.Render("usage: /provider [name]; type the key at the prompt, not here"))
	}
	lines := m.b.Providers()
	if arg != "" {
		return m.namedProvider(arg, lines)
	}
	items := make([]pickItem, 0, len(lines)+1)
	for _, l := range lines {
		items = append(items, pickItem{label: m.clean(l.Name), value: l.Name, desc: m.clean(l.URL) + " · " + l.KeyState})
	}
	items = append(items, pickItem{label: "+ add custom endpoint", value: customProviderValue, always: true})
	m.openPicker("provider", items, func(name string) tea.Cmd {
		if name == customProviderValue {
			m.askProviderName()
			return nil
		}
		return m.namedProvider(name, lines)
	})
	return nil
}

func (m *Model) namedProvider(name string, lines []ProviderLine) tea.Cmd {
	names := make([]string, len(lines))
	for i, l := range lines {
		if l.Name == name {
			return m.confirmProvider(l, ProviderSetup{Name: name})
		}
		names[i] = l.Name
	}
	msg := fmt.Sprintf("unknown provider %q", m.clean(name))
	if s := suggest(name, names); s != "" {
		msg += " — did you mean " + s + "?"
	}
	return m.print(errStyle.Render(msg))
}

func (m *Model) askProviderName() {
	m.openLine(&linePrompt{title: "name for the new provider (models are then <name>/<model>)", onEnter: func(name string) (tea.Cmd, string) {
		if _, err := m.b.NewProviderLine(name, ""); err != nil {
			return nil, err.Error()
		}
		m.askProviderURL(name)
		return nil, ""
	}})
}

func (m *Model) askProviderURL(name string) {
	m.openLine(&linePrompt{title: "base URL for " + name + ", e.g. https://host/v1", onEnter: func(url string) (tea.Cmd, string) {
		if url == "" {
			return nil, "a base URL is required"
		}
		l, err := m.b.NewProviderLine(name, url)
		if err != nil {
			return nil, err.Error()
		}
		return m.confirmProvider(l, ProviderSetup{Name: name, URL: url}), ""
	}})
}

// confirmProvider asks first when adding the provider reroutes model names.
// It comes before the key prompt, so a typed key never waits behind it.
func (m *Model) confirmProvider(l ProviderLine, s ProviderSetup) tea.Cmd {
	warning := m.b.ProviderWarning(l.Name)
	if warning == "" {
		return m.askProviderKey(l, s)
	}
	m.openPicker("add "+l.Name, []pickItem{{label: "add " + l.Name + " anyway", value: "add"}, {label: "cancel", value: ""}}, func(ans string) tea.Cmd {
		if ans == "" {
			return nil
		}
		return m.askProviderKey(l, s)
	})
	return m.notice(warning)
}

func (m *Model) askProviderKey(l ProviderLine, s ProviderSetup) tea.Cmd {
	if !l.AskKey {
		next, errText := m.saveProvider(s)
		if errText != "" {
			return m.print(errStyle.Render(m.clean(errText)))
		}
		return next
	}
	hint := ""
	switch {
	case l.KeyState == "key stored":
		hint = "Enter keeps the stored key"
	case l.KeepKey && strings.HasPrefix(l.KeyState, "$"):
		hint = "Enter keeps " + l.KeyState
	case l.KeepKey:
		hint = "Enter for none"
	}
	m.openLine(&linePrompt{title: "API key for " + l.Name + " at " + l.URL, hint: hint, masked: true, onEnter: func(key string) (tea.Cmd, string) {
		if key == "" && !l.KeepKey {
			return nil, "a key is required"
		}
		s.Key = key
		next, errText := m.saveProvider(s)
		s.Key = ""
		return next, errText
	}})
	return nil
}

// saveProvider stores the provider and opens /model on it.
func (m *Model) saveProvider(s ProviderSetup) (next tea.Cmd, errText string) {
	if m.running() || m.reloading {
		return nil, waitNotice
	}
	keepModel, keepNext := m.pinRef(m.model), m.pinRef(m.nextModel)
	if err := m.b.SaveProvider(s); err != nil {
		return nil, err.Error()
	}
	m.model, m.nextModel = keepModel(), keepNext()
	saved := "provider " + s.Name + " saved"
	if s.Key != "" && m.live != nil && m.live.Provider == s.Name {
		saved += " — this chat keeps its old key until /new"
	}
	return tea.Batch(m.notice(saved), m.openModelPicker(s.Name)), ""
}

// pinRef returns what ref must become after a change of providers to stay on
// the provider it names now: a bare "deepseek/x" on OpenRouter would otherwise
// move to a provider called deepseek.
func (m *Model) pinRef(ref string) func() string {
	provider, bare := m.b.ProviderOf(ref), m.b.BareModel(ref)
	return func() string {
		if ref == "" || provider == "" || m.b.ProviderOf(ref) == provider {
			return ref
		}
		return provider + "/" + bare
	}
}
