package tui

import (
	"context"
	"fmt"

	tea "charm.land/bubbletea/v2"
)

func (m *Model) cmdModel(name string) tea.Cmd {
	if name != "" {
		return m.setModel(name)
	}
	p := m.openPicker("model", m.modelItems(m.b.Models()), m.setModel)
	p.canDefault = true
	p.onDefault = m.setDefaultModel
	var fetches []tea.Cmd
	for _, src := range m.b.ModelSources() {
		fetches = append(fetches, func() tea.Msg {
			names, err := src.Fetch(context.Background())
			return modelListMsg{to: p, provider: src.Provider, names: names, err: err}
		})
	}
	return tea.Batch(fetches...)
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
	if msg.err != nil {
		return m.notice("could not list " + msg.provider + " models: " + msg.err.Error())
	}
	msg.to.add(m.modelItems(msg.names))
	return nil
}

// setDefaultModel stores name as the config default, then switches this
// session to it like setModel. The store runs first but the cross-provider
// refusal comes before it: a default that cannot be used is not stored.
func (m *Model) setDefaultModel(name string) tea.Cmd {
	if cmd, refused := m.refuseCrossProvider(name); refused {
		return cmd
	}
	if err := m.b.SetDefaultModel(name); err != nil {
		return m.print(errStyle.Render("set default: " + m.clean(err.Error())))
	}
	return tea.Batch(m.setModel(name), m.notice("default model "+m.clean(name)))
}

// setModel switches the current session's model and its context window. The
// session-log append runs in a Cmd: the log forwards model_changed to the
// chat's own message queue, and posting a message from inside Update would
// block on the program's unbuffered Send and hang it.
//
// A model on another provider is refused: the provider and its key are
// wired at session start, so half-migrating a live session would send the
// new model's id to the old endpoint. /new picks up the new provider.
func (m *Model) setModel(name string) tea.Cmd {
	if cmd, refused := m.refuseCrossProvider(name); refused {
		return cmd
	}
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

// refuseCrossProvider reports whether switching a live session to name must
// be refused because it runs on another provider, with the notice saying so.
// The bool is the signal: the notice Cmd is nil while another print is in flight.
func (m *Model) refuseCrossProvider(name string) (tea.Cmd, bool) {
	if prov := m.b.ProviderOf(name); prov != "" && m.live.Provider != "" && prov != m.live.Provider {
		return m.notice(fmt.Sprintf("%s runs on %s — /new for a %s session", m.clean(name), prov, prov)), true
	}
	return nil, false
}
