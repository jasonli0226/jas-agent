//go:build !windows

package tools

import (
	"testing"
)

// Each case slips past a plain string split of the command line (#474).
func TestBlockedCommand_ParsedShellSyntax(t *testing.T) {
	p := policy(t)
	for _, cmd := range []string{
		"cat .e''nv",
		`cat ".e"nv`,
		"cat .e$X''nv",
		"cat${IFS}.env",
		"cat$IFS.env",
		"cat ${X:-.env}",
		"echo $(cat .e''nv)",
		"(cat .e''nv)",
		"echo `cat .e''nv`",
		`x=$(cat .e""nv)`,
		"cat < .e''nv",
		`cat "$HOME/.ss"h/id_rsa`,
		"cat ~/.ss''h/id_rsa",
		"e''nv",
		`/usr/bin/e"nv"`,
		"pr''intenv",
		`"env" | sort`,
		"sudo e''nv",
		"cat 'unterminated",
		`cat $'\56env'`,
		`cat $'\x2e'env`,
		`$'cat' $'\56\145nv'`,
		`$'e\x6ev'`,
	} {
		if !blockedCommand(p, cmd) {
			t.Errorf("%q: want blocked", cmd)
		}
	}
}

func TestBlockedCommand_ParsedShellSyntaxAllowsOrdinaryCommands(t *testing.T) {
	p := policy(t)
	for _, cmd := range []string{
		`cat "$f"`,
		"go test $PKGS ./...",
		"echo envoy.go",
		"go env GOPATH",
		"cat <<'EOF'\n#!/usr/bin/env python\nEOF",
		"echo $(date) ${X:-default}",
		"[[ -n $x ]] && echo ok",
		"for f in *.go; do gofmt -l \"$f\"; done",
	} {
		if blockedCommand(p, cmd) {
			t.Errorf("%q: want allowed", cmd)
		}
	}
}
