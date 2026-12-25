package tools

import (
	"path"
	"strings"

	"mvdan.cc/sh/v3/syntax"
)

// fetchCommands print what they download unless told otherwise.
var fetchCommands = map[string]bool{"curl": true, "wget": true, "http": true, "https": true, "xh": true}

// dumpBrowsers print a page only with -dump.
var dumpBrowsers = map[string]bool{"lynx": true, "w3m": true, "links": true}

var shellsWithC = map[string]bool{"sh": true, "bash": true, "zsh": true, "dash": true}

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
		c, ok := n.(*syntax.CallExpr)
		if !ok {
			return true
		}
		o, hit := r.callFetches(c.Args)
		fetch = fetch || hit
		if origin == "" {
			origin = o
		}
		return true
	})
	return origin, fetch
}

// callFetches classifies one call; args[0] may be a wrapper.
func (r wordReader) callFetches(args []*syntax.Word) (string, bool) {
	i := r.commandIndex(args)
	if i < 0 {
		return "", false
	}
	rest := args[i+1:]
	for _, name := range r.readings(args[i]) {
		switch base := path.Base(name); {
		case fetchCommands[base]:
			return r.firstURL(rest), true
		case base == "gh" && len(rest) > 0 && r.readings(rest[0])[0] == "api":
			return "https://api.github.com", true
		case dumpBrowsers[base] && r.hasArg(rest, "-dump"):
			return r.firstURL(rest), true
		case base == "eval":
			return ShellFetch(r.joined(rest))
		case shellsWithC[base]:
			for k, a := range rest {
				if r.readings(a)[0] == "-c" && k+1 < len(rest) {
					return ShellFetch(r.readings(rest[k+1])[0])
				}
			}
		}
	}
	return "", false
}

// commandIndex skips the wrappers callsEnv knows, plus env and its VAR=value
// assignments, and returns the index of the command they run, or -1.
func (r wordReader) commandIndex(args []*syntax.Word) int {
	wrapped, skipNext := false, false
	for i, a := range args {
		name := r.readings(a)[0]
		switch {
		case skipNext:
			skipNext = false
		case envWrappers[path.Base(name)] || path.Base(name) == "env":
			wrapped = true
		case wrapped && strings.HasPrefix(name, "-"):
			skipNext = len(name) == 2
		case wrapped && (numericArg.MatchString(name) || strings.Contains(name, "=")):
		default:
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
