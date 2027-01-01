package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
)

// customProvider's models are bare ids, without a provider prefix.
const customProvider = "custom"

func (m *Model) cmdModel(name string) tea.Cmd {
	if name != "" {
		return m.setModel(name)
	}
	return m.openModelPicker("")
}

// openModelPicker lists every configured provider's models, or only
// provider's. Another vendor's ids can contain the name
// ("openrouter/deepseek/x"), so a typed filter would not be enough.
func (m *Model) openModelPicker(provider string) tea.Cmd {
	p := m.openPicker("model", m.modelItems(m.b.Models()), m.pickModel)
	if provider != "" && provider != customProvider {
		p.title += " · " + provider
		p.only = provider + "/"
		p.empty = "no models listed; Esc, then /model " + provider + "/<id>"
	}
	p.canDefault = true
	p.onDefault = m.setDefaultModel
	var fetches []tea.Cmd
	for _, src := range m.b.ModelSources() {
		if p.awaits(src.Provider) {
			p.pending++
		}
		fetches = append(fetches, func() tea.Msg {
			names, err := src.Fetch(context.Background())
			return modelListMsg{to: p, provider: src.Provider, names: names, err: err}
		})
	}
	return tea.Batch(fetches...)
}

// pickModel is a choice in the picker. The picker can stay open while a task
// result starts a turn, so it waits like a typed /model.
func (m *Model) pickModel(name string) tea.Cmd {
	if m.running() || m.reloading {
		return m.notice(waitNotice)
	}
	return m.setModel(name)
}

func (m *Model) modelItems(names []string) []pickItem {
	items := make([]pickItem, len(names))
	for i, n := range names {
		items[i] = pickItem{label: m.clean(n), value: n}
	}
	return items
}

// modelListMsg is one provider's fetched model list, for the picker it was
// fetched for.
type modelListMsg struct {
	to       *picker
	provider string
	names    []string
	err      error
}

// onModelList adds a fetched list to its picker. Once that picker is closed
// the result is dropped, a failure too: nobody is waiting for it.
func (m *Model) onModelList(msg modelListMsg) tea.Cmd {
	if msg.to != m.picker && (m.stash == nil || msg.to != m.stash.picker) {
		return nil
	}
	if msg.to.awaits(msg.provider) {
		msg.to.pending = max(msg.to.pending-1, 0)
	}
	if msg.err != nil {
		return m.notice("could not list " + msg.provider + " models: " + msg.err.Error())
	}
	msg.to.add(m.modelItems(msg.names))
	return nil
}

// setDefaultModel stores name as the config default, then switches to it like
// setModel. A model on another provider is checked first: a default that
// cannot be used is not stored.
func (m *Model) setDefaultModel(name string) tea.Cmd {
	if m.running() || m.reloading {
		return m.notice(waitNotice)
	}
	prov, cross := m.crossProvider(name)
	if !cross {
		if err := m.b.SetDefaultModel(name); err != nil {
			return m.defaultFailed(err)
		}
		return tea.Batch(m.setModel(name), m.notice("default model "+m.clean(name)))
	}
	if err := m.b.CheckModel(name); err != nil {
		return m.print(errStyle.Render(m.clean(err.Error())))
	}
	stored, ok := m.storeNextDefault(name)
	if !ok {
		return stored
	}
	return tea.Batch(stored, m.offerNew(name, prov, pickItem{label: "keep this chat", value: crossKeep}))
}

func (m *Model) defaultFailed(err error) tea.Cmd {
	return m.print(errStyle.Render("set default: " + m.clean(err.Error())))
}

// storeNextDefault stores name as the config default and as the model the
// next /new starts on; this chat keeps its own. False when storing failed.
func (m *Model) storeNextDefault(name string) (tea.Cmd, bool) {
	if err := m.b.SetDefaultModel(name); err != nil {
		return m.defaultFailed(err), false
	}
	m.nextModel = name
	return m.notice("default model " + name + " — /new starts on it"), true
}

// crossProvider names the provider name runs on when that is not the live
// session's.
func (m *Model) crossProvider(name string) (provider string, cross bool) {
	p := m.b.ProviderOf(name)
	return p, p != "" && m.live.Provider != "" && p != m.live.Provider
}

// The answers to offerNew.
const (
	crossNew  = "new"
	crossSave = "save"
	crossKeep = "keep"
)

// offerNew asks whether to start a new session on name, which runs on
// provider prov; other is the answer that keeps this chat. A chat without
// messages has nothing to keep and starts at once.
func (m *Model) offerNew(name, prov string, other pickItem) tea.Cmd {
	if len(m.live.Session.Messages()) == 0 {
		return m.startNew(name)
	}
	title := fmt.Sprintf("%s runs on %s (this chat: %s)", m.clean(name), prov, m.live.Provider)
	m.openPicker(title, []pickItem{{label: "start a new session now", value: crossNew}, other}, func(ans string) tea.Cmd {
		switch ans {
		case crossNew:
			return m.startNew(name)
		case crossSave:
			if m.running() || m.reloading {
				return m.notice(waitNotice)
			}
			cmd, _ := m.storeNextDefault(name)
			return cmd
		}
		return nil
	})
	return nil
}

// setModel switches the current session's model and its context window. The
// session-log append runs in a Cmd: the log forwards model_changed to the
// chat's own message queue, and posting a message from inside Update would
// block on the program's unbuffered Send and hang it.
//
// A model on another provider gets a new session instead: this one's
// conversation must not be sent to a different vendor.
func (m *Model) setModel(name string) tea.Cmd {
	if prov, cross := m.crossProvider(name); cross {
		if err := m.b.CheckModel(name); err != nil {
			return m.print(errStyle.Render(m.clean(err.Error())))
		}
		return m.offerNew(name, prov, pickItem{label: "save as default for new sessions", value: crossSave})
	}
	m.nextModel = ""
	bare := m.b.BareModel(name) // requests carry the bare id, never the provider prefix
	m.model, m.live.Model = name, bare
	if w, known := m.b.Window(bare); w > 0 { // a zero window would make every request too big
		m.window = w
		if m.live.Budget != nil {
			m.live.Budget.Window = w
			m.relief = m.live.Budget.EffWindow()
		}
		m.tipWindow(bare, known)
	}
	live := m.live
	lines := []string{"model " + name}
	if n := m.b.EffortNotice(name); n != "" {
		lines = append(lines, n)
	}
	return tea.Batch(
		func() tea.Msg {
			if err := live.Session.SetModel(bare); err != nil {
				return noticeMsg{"event log error: " + m.clean(err.Error())}
			}
			return nil
		},
		m.notice(lines...),
	)
}
