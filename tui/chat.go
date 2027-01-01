package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/textarea"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/colorprofile"
	"github.com/charmbracelet/x/ansi"
	"github.com/jasonli0226/jas-agent/core"
	"golang.org/x/term"
)

const (
	defaultWidth   = 80
	inputMaxHeight = 10 // visible rows; a taller draft scrolls
	// inputMaxContent caps the draft in visual rows (the textarea's own
	// line limit). Without it the textarea treats MaxHeight as the content
	// cap and newlines stop at 10 lines (#177).
	inputMaxContent = 10000
)

// Options configures the chat.
type Options struct {
	Level    core.Level
	Model    string
	Root     string // project folder shown in the status line
	Windows  bool
	Continue bool   // resume the newest session for this project at start
	Name     string // title for the first session (--name); "" leaves it as is
	Version  string // build version, shown once in the start banner
	Now      func() time.Time
	Redact   func(string) string // masks secrets in text the chat prints; nil is identity
	Hints    bool                // show one-time tips that teach a command when it would help
	WebTools bool                // web_fetch/web_search are on (no link hint)
}

// usage is the token use seen in this chat's runs on the current session.
type usage struct {
	prompt  int // prompt tokens of the last request
	in, out int // totals
	// Parts of in (cached, cacheWrite) and of out (reasoning), as the
	// provider reported them; background tasks report in and out only.
	cached, cacheWrite, reasoning int
}

// sub is u minus an earlier snapshot of the same totals; prompt is u's.
func (u usage) sub(at usage) usage {
	return usage{
		prompt: u.prompt, in: u.in - at.in, out: u.out - at.out,
		cached: u.cached - at.cached, cacheWrite: u.cacheWrite - at.cacheWrite, reasoning: u.reasoning - at.reasoning,
	}
}

// Messages the model posts to itself.
type (
	printedMsg struct{}
	closedMsg  struct{ err error }
)

// New returns the chat model for b.
func New(b Backend, o Options) *Model {
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Redact == nil {
		o.Redact = func(s string) string { return s }
	}
	in := textarea.New()
	in.Prompt = "› "
	in.ShowLineNumbers = false
	in.DynamicHeight = true
	in.MinHeight = 1
	in.MaxHeight = inputMaxHeight
	in.MaxContentHeight = inputMaxContent
	in.SetHeight(1)
	// Enter submits; Alt/Shift+Enter and Ctrl+J (portable LF) insert a newline.
	// On native Windows, onKey also rewrites plain Enter to shift+enter when
	// GetAsyncKeyState says Shift is held (terminals that drop the modifier).
	in.KeyMap.InsertNewline = key.NewBinding(key.WithKeys("alt+enter", "shift+enter", "ctrl+j"))
	st := textarea.DefaultDarkStyles()
	st.Cursor.Blink = false
	st.Focused.CursorLine = lipgloss.NewStyle()
	in.SetStyles(st)
	in.SetWidth(defaultWidth)
	in.Focus()
	m := &Model{
		b: b, o: o, profile: b.Profile(), input: in, width: defaultWidth, model: o.Model,
		tr: Transcript{Width: defaultWidth, Skills: b.SkillFiles()}, after: tea.Tick,
	}
	// send is set after New (Run needs the program first), so read it late.
	m.gate = NewGate(o.Level, o.Windows, o.Redact, func(msg tea.Msg) { m.send(msg) })
	return m
}

// Run runs the chat on in/out until the user quits or ctx ends.
func Run(ctx context.Context, b Backend, o Options, in io.Reader, out io.Writer) error {
	m := New(b, o)
	// Init can print the banner before Bubble Tea sends ColorProfileMsg.
	m.colors = colorprofile.Detect(out, os.Environ())
	p := tea.NewProgram(m, tea.WithContext(ctx), tea.WithInput(in), tea.WithOutput(out), tea.WithColorProfile(m.colors))
	m.send, m.out = p.Send, out
	// Init prints the banner before the first WindowSizeMsg arrives.
	if f, ok := out.(*os.File); ok {
		if w, _, err := term.GetSize(int(f.Fd())); err == nil && w > 0 {
			m.setWidth(w)
		}
	}
	_, err := p.Run()
	return errors.Join(m.err, err, m.shutdown())
}

// Init opens the first session, after the start banner — a resumed
// session (Continue) skips the banner.
func (m *Model) Init() tea.Cmd {
	if m.o.Continue {
		return m.openFirst()
	}
	return tea.Batch(m.openFirst(), m.print(m.banner()...))
}

func (m *Model) setWidth(w int) {
	m.width = w
	m.tr.Width = w
	m.input.SetWidth(w)
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.ColorProfileMsg:
		m.colors = msg.Profile
	case tea.WindowSizeMsg:
		m.height = msg.Height
		m.setWidth(msg.Width)
	case tea.KeyPressMsg:
		return m, m.onKey(msg)
	case tea.PasteMsg:
		m.lastKey = m.o.Now()
		if !m.quitting && m.line != nil {
			m.line.paste(msg.Content)
		} else if !m.quitting && m.picker == nil {
			return m, m.onPaste(msg)
		}
	case droppedFilesMsg:
		if !m.quitting {
			return m, m.notice(droppedRows(msg.names)...)
		}
	case hintMsg:
		m.tip(msg.id, msg.text)
		return m, nil
	case sessionMsg:
		return m, m.onSession(msg)
	case textMsg:
		if msg.gen == m.gen {
			return m, m.print(m.tr.Text(msg.s, m.o.Now())...)
		}
	case reasoningMsg:
		if msg.gen == m.gen {
			return m, m.print(m.tr.Reasoning(msg.s, m.o.Now())...)
		}
	case eventMsg:
		if msg.gen == m.gen {
			return m, m.onEvent(msg)
		}
	case runDoneMsg:
		if msg.gen == m.gen {
			return m, m.onRunDone(msg)
		}
	case compactDoneMsg:
		if msg.gen == m.gen {
			return m, m.onCompactDone(msg)
		}
	case reloadDoneMsg:
		return m, m.onReloadDone(msg)
	case newContextMsg:
		return m, m.onNewContext(msg)
	case profileDoneMsg:
		return m, m.onProfileDone(msg)
	case tickMsg:
		return m, m.onTick()
	case parkedTickMsg:
		return m, m.onParkedTick()
	case approvalMsg:
		return m, m.onApproval(msg)
	case viewPageMsg:
		return m, m.onViewPage(msg)
	case deliveryViewedMsg:
		m.deliverViewing = false
		return m, nil
	case viewDoneMsg:
		m.onViewDone(msg)
		return m, nil
	case approvalGoneMsg:
		return m, m.onApprovalGone(msg)
	case askMsg:
		return m, m.onAsk(msg)
	case taskStartedMsg:
		return m, m.onTaskStarted(msg)
	case bangDoneMsg:
		return m, m.onBangDone(msg)
	case checkDoneMsg:
		return m, m.onCheckDone(msg)
	case modelListMsg:
		return m, m.onModelList(msg)
	case noticeMsg:
		return m, m.print(m.tr.Notice(dimStyle.Render(msg.s))...)
	case printedMsg:
		m.printing, m.inflight = false, nil
		return m, m.flush()
	case closedMsg:
		return m, m.onClosed(msg)
	}
	return m, nil
}

// View implements tea.Model.
func (m *Model) View() tea.View {
	chrome := m.chromeView()
	below := lineCount(chrome)
	var parts []string
	panel := m.toolExpandView(m.expandRows(below))
	if tp := m.taskPanelView(); tp != "" {
		panel = strings.TrimPrefix(panel+"\n"+tp, "\n")
	}
	if panel != "" {
		below += lineCount(panel)
	}
	if live := m.liveView(below); live != "" {
		parts = append(parts, live)
	}
	if panel != "" {
		parts = append(parts, panel)
	}
	parts = append(parts, chrome)
	frame := strings.Join(parts, "\n")
	if pending := m.pendingView(lineCount(frame)); pending != "" {
		frame = pending + "\n" + frame
	}
	// The zero KeyboardEnhancements still requests basic key disambiguation
	// (Bubble Tea always sets that flag): Kitty keyboard + modifyOtherKeys=2
	// report Shift+Enter where the terminal supports them. Windows Terminal
	// (pre-Kitty) still needs the GetAsyncKeyState fallback in onKey.
	return tea.NewView(frame)
}

// chromeView is the frame below the live region and expand panel: queued
// rows, prompts, the input between its rules, and the status line.
func (m *Model) chromeView() string {
	// A blank line keeps the input apart from the agent text above it.
	parts := []string{""}
	for _, q := range m.queued {
		parts = append(parts, m.queuedRow("↳ ", q))
	}
	for _, q := range m.followUps {
		parts = append(parts, m.queuedRow("↳ after run: ", q))
	}
	if l := m.bangLine(); l != "" {
		parts = append(parts, l)
	}
	if l := m.checkLine(); l != "" {
		parts = append(parts, l)
	}
	if l := m.loader(); l != "" {
		parts = append(parts, l)
	}
	if p := m.prompt(); p != "" {
		parts = append(parts, p)
	}
	if m.height <= 0 || m.height >= topRuleMinHeight {
		parts = append(parts, m.rule())
	}
	if m.line != nil {
		parts = append(parts, m.lineView())
	} else if m.picker != nil {
		parts = append(parts, m.picker.view(m.width))
	} else {
		parts = append(parts, m.input.View())
		if menu := m.slashMenu(); menu != nil && len(menu.visible()) > 0 {
			parts = append(parts, menu.rows(m.width))
		}
	}
	if m.height <= 0 || m.height >= ruleMinHeight {
		parts = append(parts, m.rule())
	}
	parts = append(parts, m.statusLine())
	return strings.Join(parts, "\n")
}

// liveView is the streaming region, cut to its newest lines that fit above
// the rest of the frame (below rows tall) so an open expand panel and a tall
// block never overflow the terminal together (#404). The cut is display
// only: finished blocks still print whole to scrollback.
func (m *Model) liveView(below int) string {
	live := m.tr.Live()
	if live == "" || m.height <= 0 {
		return live
	}
	lines := strings.Split(live, "\n")
	keep := min(len(lines), max(m.height-below, 0))
	return strings.Join(lines[len(lines)-keep:], "\n")
}

// queuedRowLines caps the rows one queued message wraps to, so a long
// paste cannot push the input off screen.
const queuedRowLines = 3

// queuedRow is a queued message on one line, word-wrapped to the width
// under a hanging indent and cut to queuedRowLines with an ellipsis.
func (m *Model) queuedRow(lead, text string) string {
	line := lead + strings.Join(strings.Fields(text), " ")
	if m.width <= 0 {
		return dimStyle.Render(line)
	}
	const indent = "  "
	lines := wrapWords(line, m.width)
	if len(lines) > 1 {
		lines = append(lines[:1], wrapWords(strings.Join(lines[1:], " "), m.width-len(indent))...)
	}
	if len(lines) > queuedRowLines {
		lines = lines[:queuedRowLines]
		lines[queuedRowLines-1] = ansi.Truncate(lines[queuedRowLines-1]+" …", m.width-len(indent), "…")
	}
	for i := 1; i < len(lines); i++ {
		lines[i] = indent + lines[i]
	}
	return perLine(dimStyle, strings.Join(lines, "\n"))
}

func lineCount(s string) int { return strings.Count(s, "\n") + 1 }

// pendingView renders the blocks not yet in scrollback, which stay on
// screen above the live region so a finished block never blinks out
// between leaving Live and its Println. Only the last lines that fit above
// the rest of the frame (below rows tall) show: a resumed transcript is
// hundreds of lines, and a frame taller than the terminal is left to
// Bubble Tea to trim (#272). All of it still goes to scrollback.
func (m *Model) pendingView(below int) string {
	pending := slices.Concat(m.inflight, m.outbox)
	if len(pending) == 0 {
		return ""
	}
	lines := strings.Split(strings.Join(pending, "\n"), "\n")
	if m.height > 0 {
		lines = lines[len(lines)-min(len(lines), max(m.height-below, 0)):]
	}
	return strings.Join(lines, "\n")
}

// prompt is the slot between the queued list and the input where the
// approval prompt renders.
func (m *Model) prompt() string {
	if m.approval != nil {
		return boldStyle.Render(ansi.Wrap(m.approval.prompt, m.width, ""))
	}
	if m.deliver != nil {
		return boldStyle.Render(ansi.Wrap(m.deliveryPrompt(m.deliver.ids), m.width, ""))
	}
	return m.askPrompt()
}

// ruleMinHeight is the shortest terminal that still gets the rule between
// the input and the status line; below it every row goes to content.
// topRuleMinHeight is the shortest that also gets the rule above the input:
// that row is only worth spending on a tall terminal (#399).
const (
	ruleMinHeight    = 20
	topRuleMinHeight = 30
)

// rule is the dim horizontal line framing the input.
func (m *Model) rule() string {
	return dimStyle.Render(strings.Repeat("─", m.width))
}

func (m *Model) statusLine() string {
	running, waiting := 0, 0
	if m.live != nil && m.live.Tasks != nil {
		running, waiting = m.live.Tasks.Running(), m.live.Tasks.Waiting()
	}
	if m.hint != "" {
		return dimStyle.Render(ansi.Truncate(m.hint, m.width, "…"))
	}
	return statusInfo{
		Profile: m.profile, Model: m.model, Level: m.gate.Level(), Prompt: m.usage.prompt, Window: m.window, Relief: m.relief,
		In: m.usage.in, Cached: m.usage.cached, Out: m.usage.out, Root: m.o.Root, Branch: m.branch, Title: m.title(),
		Queued: len(m.queued) + len(m.followUps), Tasks: running, Waiting: waiting, ShowThinking: m.tr.ShowThinking,
	}.Render(m.width)
}

// title is the open session's title, "" before one opens or when unset.
func (m *Model) title() string {
	if m.live == nil {
		return ""
	}
	return m.live.Session.Title()
}

// expandMaxLines caps how many output lines the Ctrl+O panel shows at once;
// expandMinLines is its floor on a short terminal. expandLiveRows is kept free
// above the panel so a streaming reply stays visible while it is open.
const (
	expandMaxLines = 20
	expandMinLines = 4
	expandLiveRows = 3
)

// expandRows is how many output lines the expand panel shows with chrome
// rows of frame below it.
func (m *Model) expandRows(chrome int) int {
	if m.height <= 0 {
		return expandMaxLines
	}
	room := m.height - chrome - 1 - expandLiveRows // 1: the panel's header row
	return min(expandMaxLines, max(room, expandMinLines))
}

// toolExpandView is the live-region panel for the latest tool's full output,
// showing at most maxLines output lines.
func (m *Model) toolExpandView(maxLines int) string {
	if !m.toolExpand {
		return ""
	}
	out := strings.TrimRight(m.lastTool.Output, "\n")
	if m.lastTool.Tool == "" || out == "" {
		return dimStyle.Render("no tool output to expand  (Ctrl+O collapse)")
	}
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		lines[i] = core.Sanitize(line)
	}
	off := m.toolExpandOff
	if off < 0 {
		off = 0
	}
	if off > len(lines)-1 {
		off = max(len(lines)-1, 0)
	}
	end := off + maxLines
	if end > len(lines) {
		end = len(lines)
	}
	shown := lines[off:end]
	var b strings.Builder
	head := fmt.Sprintf("▸ %s %s — full output", core.Sanitize(m.lastTool.Tool), m.lastTool.Subject)
	if len(lines) > maxLines {
		head += fmt.Sprintf("  (%d–%d/%d)", off+1, end, len(lines))
	}
	head += "  (Ctrl+O collapse)"
	b.WriteString(dimStyle.Render(ansi.Truncate(head, m.width, "…")))
	for _, line := range shown {
		b.WriteByte('\n')
		if m.width > 0 {
			line = ansi.Truncate(line, m.width, "…")
		}
		b.WriteString(dimStyle.Render(line))
	}
	return b.String()
}

// noteLastTool copies the transcript's latest tool into the expand source.
func (m *Model) noteLastTool() {
	if info := m.tr.LastTool(); info.Tool != "" {
		m.lastTool = info
		if m.toolExpand {
			m.toolExpandOff = 0
		}
	}
}

// Printed returns every block of the chat's transcript, in order (test hook).
func (m *Model) Printed() []string { return m.printed }

// Screen returns every block handed to tea.Println, in order (test hook).
func (m *Model) Screen() []string { return m.screen }

// print records blocks in the chat's transcript and shows them.
func (m *Model) print(blocks ...string) tea.Cmd {
	m.printed = append(m.printed, blocks...)
	return m.emit(blocks...)
}

// emit queues blocks for scrollback. Commands run concurrently, so only one
// Println is in flight at a time; it acknowledges itself with printedMsg and
// the next batch goes out then, which keeps blocks in order.
func (m *Model) emit(blocks ...string) tea.Cmd {
	// Println bypasses the renderer that adapts the live view to the
	// terminal. Convert only the display copy, leaving the transcript intact.
	if m.colors != colorprofile.Unknown && m.colors != colorprofile.TrueColor {
		blocks = slices.Clone(blocks)
		for i, block := range blocks {
			var buf strings.Builder
			w := colorprofile.Writer{Forward: &buf, Profile: m.colors}
			_, _ = w.WriteString(block)
			blocks[i] = buf.String()
		}
	}
	m.screen = append(m.screen, blocks...)
	m.outbox = append(m.outbox, blocks...)
	return m.flush()
}

// flush sends the outbox if no print is in flight. Once quitting with
// nothing left to do, it ends the program after the last print.
func (m *Model) flush() tea.Cmd {
	if m.printing {
		return nil
	}
	done := m.quitting && !m.running() && !m.closing
	if len(m.outbox) == 0 {
		if done {
			return tea.Quit
		}
		return nil
	}
	body := strings.Join(m.outbox, "\n")
	if done {
		m.outbox = nil
		return tea.Sequence(tea.Println(body), tea.Quit)
	}
	m.inflight, m.outbox = m.outbox, nil
	m.printing = true
	return tea.Sequence(tea.Println(body), func() tea.Msg { return printedMsg{} })
}
