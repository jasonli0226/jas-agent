package tools

import (
	"path"
	"regexp"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"

	"github.com/jasonli0226/jas-agent/core"
)

// maxReadings caps the readings of one word when several assigned values
// combine; past it, extra combinations are dropped.
const maxReadings = 64

// parsedDenied reads cmd as the shell would (quote removal, nested
// substitutions, redirects) and applies the deny floor to every word. A part
// it cannot know statically is read both as empty and as a word break, so
// `.e$X''nv` and `cat${IFS}.env` both resolve to `.env`; a variable assigned
// anywhere in cmd is also read as each value it is given. Unparseable input
// is denied: whatever the filter cannot read must not pass as harmless.
func parsedDenied(p core.ExecPolicy, cmd, home string) bool {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		return true
	}
	r := wordReader{home: home, vars: assignedValues(f, home)}
	denied := false
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.CallExpr:
			denied = denied || r.callsEnv(n.Args)
		case *syntax.Word:
			for _, s := range r.readings(n) {
				denied = denied || deniedReading(p, s)
			}
		}
		return !denied
	})
	return denied
}

// deniedReading also checks each whitespace field: a heredoc body or quoted
// string is a single word, but the old filter split it, and it must not get
// weaker.
func deniedReading(p core.ExecPolicy, r string) bool {
	if p.DeniedToken(r) {
		return true
	}
	for _, f := range strings.Fields(r) {
		if p.DeniedToken(f) {
			return true
		}
	}
	return false
}

// assignedValues collects every static value each variable is assigned in
// f, regardless of order or scope: over-reading only makes the filter
// stricter.
func assignedValues(f *syntax.File, home string) map[string][]string {
	vars := map[string][]string{}
	r := wordReader{home: home}
	syntax.Walk(f, func(n syntax.Node) bool {
		if a, ok := n.(*syntax.Assign); ok && a.Name != nil && a.Value != nil && a.Index == nil {
			vars[a.Name.Value] = append(vars[a.Name.Value], r.readings(a.Value)...)
		}
		return true
	})
	return vars
}

// segment is one part of a word: static text, or a part the filter cannot
// know (values lists what an assignment in the same command may give it).
type segment struct {
	text    string
	unknown bool
	values  []string
}

type wordReader struct {
	home string
	vars map[string][]string
}

func (r wordReader) segments(parts []syntax.WordPart) []segment {
	var segs []segment
	for _, part := range parts {
		switch x := part.(type) {
		case *syntax.Lit:
			segs = append(segs, segment{text: strings.ReplaceAll(x.Value, `\`, "")})
		case *syntax.SglQuoted:
			segs = append(segs, ansiC(x))
		case *syntax.DblQuoted:
			segs = append(segs, r.segments(x.Parts)...)
		case *syntax.ParamExp:
			segs = append(segs, r.param(x))
		default:
			segs = append(segs, segment{unknown: true})
		}
	}
	return segs
}

func ansiC(x *syntax.SglQuoted) segment {
	if !x.Dollar {
		return segment{text: x.Value}
	}
	s, err := expand.Literal(nil, &syntax.Word{Parts: []syntax.WordPart{x}})
	if err != nil {
		return segment{unknown: true}
	}
	return segment{text: s} // $'\56env' is .env to bash
}

func (r wordReader) param(x *syntax.ParamExp) segment {
	plain := x.Param != nil && !x.Excl && !x.Length && !x.Width &&
		x.Index == nil && x.Slice == nil && x.Repl == nil && x.Exp == nil
	if !plain {
		return segment{unknown: true}
	}
	if x.Param.Value == "HOME" && r.home != "" {
		return segment{text: r.home}
	}
	return segment{unknown: true, values: r.vars[x.Param.Value]}
}

// readings returns w with each unknown part read as empty or as one of its
// assigned values, followed by the fragments between unknown parts and the
// assigned values themselves.
func (r wordReader) readings(w *syntax.Word) []string {
	joins := []string{""}
	var frags []string
	var frag strings.Builder
	brk := func() {
		if frag.Len() > 0 {
			frags = append(frags, frag.String())
			frag.Reset()
		}
	}
	for _, s := range r.segments(w.Parts) {
		if !s.unknown {
			for i := range joins {
				joins[i] += s.text
			}
			frag.WriteString(s.text)
			continue
		}
		brk()
		frags = append(frags, s.values...)
		joins = extend(joins, s.values)
	}
	brk()
	return append(joins, frags...)
}

// extend keeps each join as is (the part read as empty) and adds it with
// each value appended, up to maxReadings.
func extend(joins, values []string) []string {
	out := joins
	for _, j := range joins {
		for _, v := range values {
			if len(out) >= maxReadings {
				return out
			}
			out = append(out, j+v)
		}
	}
	return out
}

// envWrappers run their arguments as a command; options (and one value
// after a two-letter option) and numbers (nice, timeout) may come first.
var envWrappers = map[string]bool{
	"sudo": true, "exec": true, "command": true, "nohup": true, "nice": true,
	"xargs": true, "timeout": true, "doas": true, "stdbuf": true, "setsid": true,
}

var numericArg = regexp.MustCompile(`^[0-9.]+[smhd]?$`)

// callsEnv reports a call that runs env or printenv, directly or through a
// wrapper: they print the whole environment, which redaction cannot vet.
func (r wordReader) callsEnv(args []*syntax.Word) bool {
	wrapped, skipNext := false, false
	for _, a := range args {
		segs := r.segments(a.Parts)
		if r.mayBeEnv(a, segs) {
			return true
		}
		name := r.readings(a)[0]
		switch {
		case skipNext:
			skipNext = false
		case envWrappers[path.Base(name)]:
			wrapped = true
		case wrapped && strings.HasPrefix(name, "-"):
			skipNext = len(name) == 2
		case wrapped && numericArg.MatchString(name):
		default:
			return false
		}
	}
	return false
}

// mayBeEnv reports a command word that is, or with its unknown parts
// filled could be, env or printenv. A word with no static text after its
// last slash ($CMD) is not counted: that would block every such call.
func (r wordReader) mayBeEnv(w *syntax.Word, segs []segment) bool {
	for _, s := range r.readings(w) {
		if b := path.Base(s); b == "env" || b == "printenv" {
			return true
		}
	}
	segs = afterLastSlash(segs)
	var pat strings.Builder
	static, unknown := false, false
	for _, s := range segs {
		if s.unknown {
			pat.WriteString(".*")
			unknown = true
		} else {
			pat.WriteString(regexp.QuoteMeta(s.text))
			static = static || s.text != ""
		}
	}
	if !static || !unknown {
		return false
	}
	re := regexp.MustCompile("^(?:" + pat.String() + ")$")
	return re.MatchString("env") || re.MatchString("printenv")
}

func afterLastSlash(segs []segment) []segment {
	for i := len(segs) - 1; i >= 0; i-- {
		if s := segs[i]; !s.unknown {
			if k := strings.LastIndex(s.text, "/"); k >= 0 {
				return append([]segment{{text: s.text[k+1:]}}, segs[i+1:]...)
			}
		}
	}
	return segs
}
