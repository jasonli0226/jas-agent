package main

import (
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/settings"
)

// configExplain prints key's value in every layer and the one a session
// would use; layers must hold the profile that session would pick.
func configExplain(home, root string, trusted bool, layers settings.Layers, key string, out io.Writer) error {
	ex, err := settings.Explain(key, settings.ExplainInput{
		Layers:  layers,
		Trusted: trusted,
		HasRoot: root != "",
		Env:     os.Getenv,
	})
	if errors.Is(err, settings.ErrUnknownKey) {
		return usageErr("%v", err)
	}
	if err != nil {
		return err
	}
	red := errorRedactor()
	// Values come from files a cloned repository can ship.
	clean := func(s string) string { return core.Sanitize(red.Redact(s)) }
	paths := map[string]string{
		"global": settings.GlobalConfigPath(home),
	}
	if root != "" {
		paths["local"] = settings.LocalConfigPath(root)
		paths["project"] = settings.ProjectConfigPath(root)
	}
	wheres := make([]string, len(ex.Rows))
	width := 0
	for i, r := range ex.Rows {
		wheres[i] = clean(r.Where)
		if p, ok := paths[r.Layer]; ok {
			wheres[i] = displayPath(p, root)
		}
		width = max(width, len(wheres[i]))
	}
	key = clean(key) // argv can carry repository text when an agent runs this
	switch {
	case ex.Merged:
		fmt.Fprintf(out, "%s = %s   (merged)\n", key, clean(ex.Value))
	case ex.Value != "":
		fmt.Fprintf(out, "%s = %s   (%s)\n", key, clean(ex.Value), clean(string(ex.Source)))
	case ex.Source != "" && ex.Source != settings.SourceDefault:
		fmt.Fprintf(out, "%s = (empty)   (%s)\n", key, clean(string(ex.Source)))
	default:
		fmt.Fprintf(out, "%s is not set\n", key)
	}
	if ex.Summary != "" {
		fmt.Fprintln(out, "  "+ex.Summary)
	}
	for i, r := range ex.Rows {
		fmt.Fprintf(out, "  %-9s %-*s  %s\n", r.Layer, width, wheres[i], explainCell(r, clean))
	}
	applies := "next session"
	if ex.Live {
		applies = "live in the chat"
	}
	fmt.Fprintln(out, "  applies: "+applies)
	return nil
}

// explainCell is a row's value column: the value or why there is none, then
// an ignore note or the winner or merged mark.
func explainCell(r settings.ExplainRow, clean func(string) string) string {
	var parts []string
	switch {
	case !r.Set && r.Note != "":
		return "(" + r.Note + ")"
	case !r.Set:
		parts = append(parts, "(not set)")
	case r.Value == "":
		parts = append(parts, "(empty)")
	default:
		parts = append(parts, clean(r.Value))
	}
	if r.Note != "" {
		parts = append(parts, "("+r.Note+")")
	} else if r.Merged {
		parts = append(parts, "<- merged")
	} else if r.Wins && r.Set {
		parts = append(parts, "<- wins")
	}
	return strings.Join(parts, "   ")
}
