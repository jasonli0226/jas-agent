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
		"X=nv; e$X",
		"X=nv e$X",
		"X=env; $X",
		"export X=printenv; \"$X\"",
		"e$X",
		"${X}nv",
		"/usr/bin/pr${X}",
		"X=.e; cat ${X}nv",
		"command env",
		"nohup env",
		"nice -n 5 env",
		"timeout 5 env",
		"xargs env",
		"xargs -0 env",
		"sudo -u root env",
		"sudo -E nohup env",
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
		"$CMD --version",
		`"$GOBIN"/gofmt -l .`,
		"X=go; $X env GOPATH",
		"nohup go env GOPATH",
		"sudo go env GOPATH",
		"time go test ./...",
		"xargs grep env",
		"timeout 30 go test ./...",
		"cat .env.example sub/.env.sample",
		`diff .env.template "$f"`,
	} {
		if blockedCommand(p, cmd) {
			t.Errorf("%q: want allowed", cmd)
		}
	}
}
