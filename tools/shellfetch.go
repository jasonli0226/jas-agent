package tools

import (
	"path"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// fetchCommands print what they download unless told otherwise.
var fetchCommands = map[string]bool{"curl": true, "wget": true, "http": true, "https": true, "xh": true}

// dumpBrowsers print a page only with -dump.
var dumpBrowsers = map[string]bool{"lynx": true, "w3m": true, "links": true}

// ghReads are gh subcommands whose read verbs print text anyone can write
// on a public repo (issues, PRs, READMEs, logs).
var ghReads = map[string]bool{"issue": true, "pr": true, "repo": true, "release": true, "run": true, "gist": true}

var ghReadVerbs = map[string]bool{"view": true, "list": true, "diff": true, "status": true}

var shellsWithC = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true}

// cOption is a short-option cluster that includes -c (bash -lc, sh -ec).
var cOption = regexp.MustCompile(`^-[a-zA-Z]*c[a-zA-Z]*$`)

// ShellFetch reports whether cmd runs a command that prints content fetched
// from the network, and the first http(s) URL such a command is given.
// Commands are matched in command position, after wrappers, and inside the
// strings passed to eval and sh -c. Unparseable input counts as fetching:
// what the classifier cannot read must not pass as harmless.
func ShellFetch(cmd string) (origin string, fetch bool) {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		return "", true
	}
	r := wordReader{vars: assignedValues(f, "")}
	syntax.Walk(f, func(n syntax.Node) bool {
		st, ok := n.(*syntax.Stmt)
		if !ok {
			return true
		}
		c, ok := st.Cmd.(*syntax.CallExpr)
		if !ok {
			return true
		}
		o, hit := r.callFetches(c.Args, st.Redirs)
		fetch = fetch || hit
		if origin == "" {
			origin = o
		}
		return true
	})
	return origin, fetch
}

// callFetches classifies one call; args[0] may be a wrapper. redirs are the
// statement's, for a shell that reads its script from a heredoc.
func (r wordReader) callFetches(args []*syntax.Word, redirs []*syntax.Redirect) (string, bool) {
	i := r.commandIndex(args)
	if i < 0 {
		return "", false
	}
	rest := args[i+1:]
	for _, name := range r.readings(args[i]) {
		switch base := path.Base(name); {
		case fetchCommands[base]:
			return r.firstURL(rest), true
		case base == "gh" && len(rest) > 0 && r.reads(rest[0], "api"):
			return "https://api.github.com", true
		case base == "gh" && r.ghRead(rest):
			return "https://github.com", true
		case dumpBrowsers[base] && r.hasArg(rest, "-dump"):
			return r.firstURL(rest), true
		case base == "eval":
			return r.scriptFetches(append([]string{r.joined(rest)}, r.allReadings(rest)...))
		case shellsWithC[base]:
			return r.shellFetches(rest, redirs)
		}
	}
	return "", false
}

// shellFetches classifies a shell's script: the -c string, a heredoc or
// here-string, or stdin from a pipe, which cannot be read and so counts. A
// script file is not followed (a non-goal). -c is looked for anywhere, since
// options such as --rcfile take a value that would otherwise end the scan.
func (r wordReader) shellFetches(args []*syntax.Word, redirs []*syntax.Redirect) (string, bool) {
	script := false
	for k := 0; k < len(args); k++ {
		w := r.readings(args[k])[0]
		switch {
		case cOption.MatchString(w):
			for k++; k < len(args) && r.readings(args[k])[0] == "--"; k++ {
			}
			if k < len(args) {
				return r.scriptFetches(r.readings(args[k]))
			}
			return "", false
		case !strings.HasPrefix(w, "-") && !strings.HasPrefix(w, "+"):
			script = true
		}
	}
	if script {
		return "", false
	}
	for _, rd := range redirs {
		switch {
		case (rd.Op == syntax.Hdoc || rd.Op == syntax.DashHdoc) && rd.Hdoc != nil:
			return ShellFetch(r.readings(rd.Hdoc)[0])
		case rd.Op == syntax.WordHdoc && rd.Word != nil:
			return ShellFetch(r.readings(rd.Word)[0])
		}
	}
	return "", true
}

func (r wordReader) ghRead(args []*syntax.Word) bool {
	if len(args) == 0 {
		return false
	}
	for _, sub := range r.readings(args[0]) {
		if sub == "search" {
			return true
		}
		if ghReads[sub] && len(args) > 1 {
			for _, verb := range r.readings(args[1]) {
				if ghReadVerbs[verb] {
					return true
				}
			}
		}
	}
	return false
}

// reads reports whether any reading of w is want; a variable's assigned
// values count, so gh $G with G=api is read as gh api.
func (r wordReader) reads(w *syntax.Word, want string) bool {
	for _, s := range r.readings(w) {
		if s == want {
			return true
		}
	}
	return false
}

// scriptFetches classifies each candidate script text (every reading of a
// -c or eval argument) and reports the first that fetches.
func (r wordReader) scriptFetches(scripts []string) (string, bool) {
	for _, sc := range scripts {
		if o, ok := ShellFetch(sc); ok {
			return o, true
		}
	}
	return "", false
}

func (r wordReader) allReadings(args []*syntax.Word) []string {
	var out []string
	for _, a := range args {
		out = append(out, r.readings(a)...)
	}
	return out
}

// knownCommand reports a word that callFetches acts on.
func (r wordReader) knownCommand(w *syntax.Word) bool {
	for _, name := range r.readings(w) {
		b := path.Base(name)
		if fetchCommands[b] || dumpBrowsers[b] || shellsWithC[b] || b == "gh" || b == "eval" {
			return true
		}
	}
	return false
}

// commandIndex skips the wrappers callsEnv knows, plus env, and returns the
// index of the command they run, or -1. After a wrapper, which of its
// options take a value is not known, so a known command name further on wins
// over a word that may only be an option's value (sudo -u x curl, xargs -0
// curl): guessing wrong there would let a fetch through untainted.
func (r wordReader) commandIndex(args []*syntax.Word) int {
	wrapped := false
	for i, a := range args {
		name := r.readings(a)[0]
		isWrapper := envWrappers[path.Base(name)] || path.Base(name) == "env"
		switch {
		case !wrapped && isWrapper:
			wrapped = true
		case !wrapped:
			return i
		case r.knownCommand(a):
			return i
		case isWrapper || strings.HasPrefix(name, "-") ||
			numericArg.MatchString(name) || strings.Contains(name, "="):
		default:
			for k := i + 1; k < len(args); k++ {
				if r.knownCommand(args[k]) {
					return k
				}
			}
			return i
		}
	}
	return -1
}

func (r wordReader) firstURL(args []*syntax.Word) string {
	for _, a := range args {
		for _, s := range r.readings(a) {
			if strings.HasPrefix(s, "http://") || strings.HasPrefix(s, "https://") {
				return s
			}
		}
	}
	return ""
}

func (r wordReader) hasArg(args []*syntax.Word, want string) bool {
	for _, a := range args {
		if r.readings(a)[0] == want {
			return true
		}
	}
	return false
}

func (r wordReader) joined(args []*syntax.Word) string {
	parts := make([]string, len(args))
	for i, a := range args {
		parts[i] = r.readings(a)[0]
	}
	return strings.Join(parts, " ")
}
