package main

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/settings"
)

// manualPath is docs/manual.md, relative to this package.
var manualPath = filepath.Join("..", "..", "docs", "manual.md")

// TestManual_CoversEverything fails when docs/manual.md misses a CLI flag, a
// setting, a chat command, an exit code or an event type, so the manual
// cannot drift from the binary. Sources are read from the code itself.
func TestManual_CoversEverything(t *testing.T) {
	manual := readFile(t, manualPath)
	want := map[string]string{} // text that must appear → what it is

	// CLI flags: every flag registered on a FlagSet in this package, plus
	// the per-run settings flags.
	flagRE := regexp.MustCompile(`fs\.(?:Bool|String|Int)(?:Var)?\((?:&[\w.]+, )?"([\w-]+)"`)
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		for _, m := range flagRE.FindAllStringSubmatch(readFile(t, f), -1) {
			want["-"+m[1]] = "flag in " + f
		}
	}
	for _, k := range settings.Keys {
		want["`"+k.Name+"`"] = "setting"
		if k.Flag {
			want["--"+strings.ReplaceAll(k.Name, "_", "-")] = "settings flag"
		}
	}

	// Chat slash commands: the keys of tui's commands map.
	cmdRE := regexp.MustCompile(`(?m)^\t"(\w+)":\s+(?:func|\(\*Model\))`)
	for _, m := range cmdRE.FindAllStringSubmatch(readFile(t, filepath.Join("..", "..", "tui", "commands.go")), -1) {
		want["`/"+m[1]] = "chat command"
	}

	// Exit codes and event types from core.
	exitRE := regexp.MustCompile(`(?m)^\tExit\w+\s*=\s*(\d+)`)
	for _, m := range exitRE.FindAllStringSubmatch(readFile(t, filepath.Join("..", "..", "core", "exit.go")), -1) {
		want["| "+m[1]+" |"] = "exit code"
	}
	evRE := regexp.MustCompile(`(?m)^\tEv\w+\s*=\s*"(\w+)"`)
	for _, m := range evRE.FindAllStringSubmatch(readFile(t, filepath.Join("..", "..", "core", "events.go")), -1) {
		want["`"+m[1]+"`"] = "event type"
	}

	if len(want) < 50 { // the regexps above stopped matching the code
		t.Fatalf("only %d items collected; update the patterns in this test", len(want))
	}
	for text, what := range want {
		if !strings.Contains(manual, text) {
			t.Errorf("docs/manual.md is missing %s %s", what, text)
		}
	}
}

// TestUsage_ListsEverySubcommand fails when a subcommand dispatch routes is
// missing from the top-level usage text.
func TestUsage_ListsEverySubcommand(t *testing.T) {
	src := readFile(t, "main.go")
	body := src[strings.Index(src, "func dispatch("):]
	end := strings.Index(body, "\n}\n")
	if end < 0 {
		t.Fatal("end of dispatch not found in main.go")
	}
	body = body[:end]
	caseRE := regexp.MustCompile(`case "(\w+)":`)
	n := 0
	for _, m := range caseRE.FindAllStringSubmatch(body, -1) {
		if m[1] == "version" {
			continue // jas --version is listed
		}
		n++
		if !strings.Contains(usage, "jas "+m[1]) {
			t.Errorf("usage is missing `jas %s`", m[1])
		}
	}
	if n < 5 {
		t.Fatalf("found only %d subcommands; update the pattern in this test", n)
	}
}

// The built-in jas skill ships the manual so the model can answer from it in
// any project; the copy must match docs/manual.md.
func TestManual_SkillCopyMatches(t *testing.T) {
	if readFile(t, manualPath) != readFile(t, filepath.Join("manual", "jas", "references", "manual.md")) {
		t.Fatal("cmd/jas/manual/jas/references/manual.md differs from docs/manual.md: run `make manual`")
	}
}

// The model often answers from the skill's SKILL.md summary without opening
// the full manual, so the summary must name every chat command and
// subcommand too, or the model may say one does not exist.
func TestManualSkill_SummaryListsCommands(t *testing.T) {
	summary := readFile(t, filepath.Join("manual", "jas", "SKILL.md"))
	cmdRE := regexp.MustCompile(`(?m)^\t"(\w+)":\s+(?:func|\(\*Model\))`)
	cmds := cmdRE.FindAllStringSubmatch(readFile(t, filepath.Join("..", "..", "tui", "commands.go")), -1)
	if len(cmds) < 10 {
		t.Fatalf("found only %d chat commands; update the pattern in this test", len(cmds))
	}
	for _, m := range cmds {
		if !strings.Contains(summary, "`/"+m[1]) {
			t.Errorf("manual/jas/SKILL.md is missing chat command /%s", m[1])
		}
	}

	for _, sub := range dispatchSubcommands(t) {
		if !strings.Contains(summary, "`jas "+sub) {
			t.Errorf("manual/jas/SKILL.md is missing subcommand `jas %s`", sub)
		}
	}
}

// The READMEs are the first place a reader looks for what jas can do, and the
// translations have no other check to catch them falling behind.
func TestReadmes_ListEverySubcommand(t *testing.T) {
	root := filepath.Join("..", "..")
	subs := dispatchSubcommands(t)
	for _, name := range []string{"README.md", "README.zh-CN.md", "README.zh-TW.md"} {
		text := readFile(t, filepath.Join(root, name))
		for _, sub := range subs {
			if !strings.Contains(text, "`jas "+sub) {
				t.Errorf("%s is missing subcommand `jas %s`", name, sub)
			}
		}
	}
}

// docs/event-log.md is the contract external readers code against, and no
// other test ties it to the session metadata the binary writes.
func TestEventLog_ListsSessionStartedFields(t *testing.T) {
	doc := readFile(t, filepath.Join("..", "..", "docs", "event-log.md"))
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	keyRE := regexp.MustCompile(`meta\["(\w+)"\]`)
	literalRE := regexp.MustCompile(`(?s)meta := map\[string\]any\{(.*?)\n\t\}`)
	fieldRE := regexp.MustCompile(`"(\w+)":`)
	keys := map[string]bool{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		src := readFile(t, f)
		for _, m := range keyRE.FindAllStringSubmatch(src, -1) {
			keys[m[1]] = true
		}
		for _, lit := range literalRE.FindAllStringSubmatch(src, -1) {
			for _, m := range fieldRE.FindAllStringSubmatch(lit[1], -1) {
				keys[m[1]] = true
			}
		}
	}
	if len(keys) < 15 {
		t.Fatalf("found only %d session_started keys; update the patterns in this test", len(keys))
	}
	for k := range keys {
		if !strings.Contains(doc, "`"+k+"`") {
			t.Errorf("docs/event-log.md is missing session_started field `%s`", k)
		}
	}
}

func dispatchSubcommands(t *testing.T) []string {
	t.Helper()
	src := readFile(t, "main.go")
	start := strings.Index(src, "func dispatch(")
	if start < 0 {
		t.Fatal("func dispatch not found in main.go")
	}
	body := src[start:]
	end := strings.Index(body, "\n}\n")
	if end < 0 {
		t.Fatal("end of dispatch not found in main.go")
	}
	var subs []string
	for _, m := range regexp.MustCompile(`case "(\w+)":`).FindAllStringSubmatch(body[:end], -1) {
		if m[1] != "version" {
			subs = append(subs, m[1])
		}
	}
	return subs
}

// TestDocs_NoFarmFeature fails when the user-facing docs still present the
// removed farm or jas attach; the manual's Removed section may name them.
func TestDocs_NoFarmFeature(t *testing.T) {
	root := filepath.Join("..", "..")
	for _, path := range []string{
		filepath.Join(root, "README.md"),
		filepath.Join(root, "README.zh-CN.md"),
		filepath.Join(root, "README.zh-TW.md"),
		filepath.Join(root, "docs", "use-cases.md"),
		manualPath,
		filepath.Join("manual", "jas", "SKILL.md"),
	} {
		text := readFile(t, path)
		if i := strings.Index(text, "\n## Removed\n"); i >= 0 {
			rest := text[i+1:]
			end := strings.Index(rest[len("## Removed\n"):], "\n## ")
			if end < 0 {
				text = text[:i]
			} else {
				text = text[:i] + rest[len("## Removed\n")+end:]
			}
		}
		for _, banned := range []string{"jas farm", "jas attach", "`/farm"} {
			if strings.Contains(text, banned) {
				t.Errorf("%s still mentions %s", path, banned)
			}
		}
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// Windows checkouts may convert line endings to CRLF.
	return strings.ReplaceAll(string(b), "\r\n", "\n")
}

// TestManualSkill_ConfigRecipes fails when the skill's Config summary stops
// naming the basic keys, stops pointing to the full list, or gains a recipe
// that edits JSON by hand, lowers a safety setting, or runs anything but a
// config or auth command.
func TestManualSkill_ConfigRecipes(t *testing.T) {
	config := section(readFile(t, filepath.Join("manual", "jas", "SKILL.md")), "## Config", "## ")
	if config == "" {
		t.Fatal("manual/jas/SKILL.md has no ## Config section")
	}
	for _, k := range basicSettingKeys() {
		if !strings.Contains(config, "`"+k+"`") {
			t.Errorf("Config is missing basic key `%s`", k)
		}
	}
	if !strings.Contains(config, "manual → Settings") {
		t.Error("Config does not point to manual → Settings")
	}
	recipes := section(config, "### Configuring jas for the user", "### ")
	if recipes == "" {
		t.Fatal("Config has no ### Configuring jas for the user subsection")
	}
	for _, bad := range []string{"approve never", "sandbox off"} {
		if strings.Contains(recipes, bad) {
			t.Errorf("recipes lower a safety setting: %q", bad)
		}
	}
	if regexp.MustCompile(`(?i)(edit|write).{0,20}config\.json`).MatchString(recipes) {
		t.Error("recipes tell the agent to edit config.json by hand")
	}
	cmdRE := regexp.MustCompile("`(jas [^`]*)`")
	n := 0
	for _, m := range cmdRE.FindAllStringSubmatch(recipes, -1) {
		n++
		ok := false
		for _, p := range []string{"jas config set", "jas config unset", "jas config get", "jas config list", "jas config doctor", "jas auth add"} {
			ok = ok || strings.HasPrefix(m[1], p)
		}
		if !ok {
			t.Errorf("recipe runs %q; use jas config or jas auth add", m[1])
		}
		// Without --env, jas auth add prompts for the literal key: an agent
		// would hang on stdin or pull the secret through its own context.
		if strings.HasPrefix(m[1], "jas auth add") && !strings.Contains(m[1], "--env") {
			t.Errorf("recipe %q stores a literal key; use jas auth add <provider> --env NAME", m[1])
		}
	}
	if n < 5 {
		t.Errorf("found only %d recipe commands", n)
	}
}

// TestDocs_LiveKeyListsMatchMetadata fails when a doc's list of settings
// that apply to the running chat drifts from the keys marked Live.
func TestDocs_LiveKeyListsMatchMetadata(t *testing.T) {
	listRE := regexp.MustCompile("`approve`,\\s+`model`(?:,\\s+`\\w+`)*(?:,?\\s+and\\s+`\\w+`)?")
	nameRE := regexp.MustCompile("`(\\w+)`")
	want := settings.LiveKeys()
	slices.Sort(want)
	n := 0
	for _, path := range []string{manualPath, filepath.Join("..", "..", "README.md"), filepath.Join("manual", "jas", "SKILL.md")} {
		for _, list := range listRE.FindAllString(readFile(t, path), -1) {
			n++
			var got []string
			for _, m := range nameRE.FindAllStringSubmatch(list, -1) {
				got = append(got, m[1])
			}
			slices.Sort(got)
			if !slices.Equal(got, want) {
				t.Errorf("%s lists live settings %v, want %v", path, got, want)
			}
		}
	}
	if n < 3 {
		t.Fatalf("found only %d live-setting lists; update the pattern in this test", n)
	}
}

func basicSettingKeys() []string {
	var out []string
	for _, k := range settings.Keys {
		if k.Basic {
			out = append(out, k.Name)
		}
	}
	return out
}

// settingPatternRows are the pattern keys the manual lists in the model group.
var settingPatternRows = []string{"models.<name>.context_window", "providers.<name>.base_url", "providers.<name>.api"}

var settingRowRE = regexp.MustCompile("(?m)^\\| `([\\w.<>]+)` \\|")

// section returns the text after the line equal to heading, up to the next
// line starting with stop, or "" when heading is missing.
func section(text, heading, stop string) string {
	i := strings.Index(text, "\n"+heading+"\n")
	if i < 0 {
		return ""
	}
	body := text[i+len(heading)+2:]
	if j := strings.Index(body, "\n"+stop); j >= 0 {
		body = body[:j]
	}
	return body
}

func settingRowKeys(text string) []string {
	var keys []string
	for _, m := range settingRowRE.FindAllStringSubmatch(text, -1) {
		keys = append(keys, m[1])
	}
	return keys
}

// TestManual_SettingsTiers fails when the manual's Settings section stops
// leading with exactly the basic keys, or when a key is missing from, or
// repeated in, the grouped tables.
func TestManual_SettingsTiers(t *testing.T) {
	settingsText := section(readFile(t, manualPath), "## Settings", "## ")
	if settingsText == "" {
		t.Fatal("docs/manual.md has no ## Settings section")
	}

	start := section(settingsText, "### Start here", "### ")
	if start == "" {
		t.Fatal("## Settings has no ### Start here subsection")
	}
	got := map[string]bool{}
	for _, k := range settingRowKeys(start) {
		got[k] = true
	}
	for _, k := range basicSettingKeys() {
		if !got[k] {
			t.Errorf("Start here is missing basic key %q", k)
		}
		delete(got, k)
	}
	for k := range got {
		t.Errorf("Start here lists %q, which is not a basic key", k)
	}

	all := section(settingsText, "### All settings", "### ")
	if all == "" {
		t.Fatal("## Settings has no ### All settings subsection")
	}
	counts := map[string]int{}
	for _, k := range settingRowKeys(all) {
		counts[k]++
	}
	for _, k := range settings.Keys {
		if n := counts[k.Name]; n != 1 {
			t.Errorf("All settings lists %q %d times, want 1", k.Name, n)
		}
		delete(counts, k.Name)
	}
	for _, p := range settingPatternRows {
		delete(counts, p)
	}
	for k := range counts {
		t.Errorf("All settings lists unknown key %q", k)
	}

	// A group heading that repeats another heading's text takes its anchor:
	// "#### Guard" before "## Guard" would move #guard to the settings table.
	manual := readFile(t, manualPath)
	for _, g := range settings.Groups {
		title := settings.GroupTitle(g)
		if n := len(regexp.MustCompile(`(?m)^#+ `+regexp.QuoteMeta(title)+`$`).FindAllString(manual, -1)); n != 1 {
			t.Errorf("heading %q appears %d times in docs/manual.md; group headings must be unique", title, n)
		}
	}

	last := -1
	for _, g := range settings.Groups {
		title := settings.GroupTitle(g)
		i := strings.Index(all, "\n#### "+title+"\n")
		if i < 0 {
			t.Errorf("All settings has no #### %s heading", title)
			continue
		}
		if i < last {
			t.Errorf("All settings heading #### %s is out of order", title)
		}
		last = i

		want := map[string]bool{}
		for _, k := range settings.Keys {
			if k.Group == g {
				want[k.Name] = true
			}
		}
		if g == settings.GroupModel {
			for _, p := range settingPatternRows {
				want[p] = true
			}
		}
		for _, k := range settingRowKeys(section(all, "#### "+title, "#### ")) {
			if !want[k] {
				spec, _ := settings.LookupKey(k)
				t.Errorf("#### %s lists %q, but its Group is %q", title, k, spec.Group)
			}
			delete(want, k)
		}
		for k := range want {
			t.Errorf("#### %s is missing %q", title, k)
		}
	}
}
