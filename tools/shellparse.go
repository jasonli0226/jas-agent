package tools

import (
	"path"
	"strings"

	"mvdan.cc/sh/v3/expand"
	"mvdan.cc/sh/v3/syntax"

	"github.com/jasonli0226/jas-agent/core"
)

// parsedDenied reads cmd as the shell would (quote removal, nested
// substitutions, redirects) and applies the deny floor to every word. A part
// it cannot know statically is read both as empty and as a word break, so
// `.e$X''nv` and `cat${IFS}.env` both resolve to `.env`. Unparseable input is
// denied: whatever the filter cannot read must not pass as harmless.
func parsedDenied(p core.ExecPolicy, cmd, home string) bool {
	f, err := syntax.NewParser(syntax.Variant(syntax.LangBash)).Parse(strings.NewReader(cmd), "")
	if err != nil {
		return true
	}
	denied := false
	syntax.Walk(f, func(n syntax.Node) bool {
		switch n := n.(type) {
		case *syntax.CallExpr:
			denied = denied || callsEnv(n.Args, home)
		case *syntax.Word:
			for _, r := range wordReadings(n, home) {
				denied = denied || deniedReading(p, r)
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

// callsEnv reports a call whose command name, after sudo/exec, is env or
// printenv: they print the whole environment, which redaction cannot vet.
func callsEnv(args []*syntax.Word, home string) bool {
	for _, a := range args {
		rs := wordReadings(a, home)
		if len(rs) == 0 {
			return false
		}
		switch path.Base(rs[0]) {
		case "sudo", "exec":
			continue
		case "env", "printenv":
			return true
		}
		return false
	}
	return false
}

// wordReadings returns w with unknown parts read as empty, followed by the
// fragments between unknown parts.
func wordReadings(w *syntax.Word, home string) []string {
	var joined, frag strings.Builder
	var frags []string
	brk := func() {
		if frag.Len() > 0 {
			frags = append(frags, frag.String())
			frag.Reset()
		}
	}
	lit := func(s string) {
		joined.WriteString(s)
		frag.WriteString(s)
	}
	var walk func(parts []syntax.WordPart)
	walk = func(parts []syntax.WordPart) {
		for _, part := range parts {
			switch x := part.(type) {
			case *syntax.Lit:
				lit(strings.ReplaceAll(x.Value, `\`, ""))
			case *syntax.SglQuoted:
				if !x.Dollar {
					lit(x.Value)
				} else if s, err := expand.Literal(nil, &syntax.Word{Parts: []syntax.WordPart{x}}); err == nil {
					lit(s) // $'\56env' is .env to bash
				} else {
					brk()
				}
			case *syntax.DblQuoted:
				walk(x.Parts)
			case *syntax.ParamExp:
				if home != "" && isPlainParam(x, "HOME") {
					lit(home)
				} else {
					brk()
				}
			default:
				brk()
			}
		}
	}
	walk(w.Parts)
	brk()
	return append([]string{joined.String()}, frags...)
}

func isPlainParam(x *syntax.ParamExp, name string) bool {
	return x.Param != nil && x.Param.Value == name && !x.Excl && !x.Length &&
		!x.Width && x.Index == nil && x.Slice == nil && x.Repl == nil && x.Exp == nil
}
