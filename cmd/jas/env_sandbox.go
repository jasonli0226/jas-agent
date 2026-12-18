package main

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
	"github.com/jasonli0226/jas-agent/sandbox"
)

// backendsFor lists the sandbox backends for a spec, strongest first;
// tests replace it.
var backendsFor = sandbox.Backends

// noBackends reports whether this OS has no backend at all. Which backends
// exist does not depend on the spec, so the zero spec answers it before
// one is built.
func noBackends() bool { return len(backendsFor(sandbox.Spec{})) == 0 }

// resolveSandbox resolves the sandbox setting for a session about to open.
// It sets e.policy.Sandbox (nil when nothing confines), e.sandbox for the
// record, e.sandboxTemp (the private temp folder the session owns, "" when
// nothing confines) and e.sandboxNotice (auto's fallback warning). A level
// this machine cannot meet is a usage error, and leaves env unchanged.
func (e *env) resolveSandbox() error {
	level, err := sandbox.ParseLevel(cmp.Or(e.cfg.Sandbox, string(sandbox.LevelOff))) // a zero Run is off
	if err != nil {
		return usageErr("%v", err)
	}
	if level == sandbox.LevelOff {
		e.setSandbox(sandbox.NewSession(level, sandbox.Spec{}, nil, ""), "", "")
		return nil
	}
	if noBackends() {
		// Nothing would enforce a spec, so none is built: a root or grant
		// BuildSpec refuses must not stop auto, and no temp folder is made.
		res, err := sandbox.Resolve(level, sandbox.Spec{}, nil)
		if err != nil {
			return usageErr("%v; run jas sandbox check", err)
		}
		e.setSandbox(res.Session, "", res.Notice)
		return nil
	}
	cacheBase, _ := os.UserCacheDir() // "" makes PrivateTempDir fail with the reason
	tmp, err := sandbox.PrivateTempDir(cacheBase)
	if err != nil {
		why := strings.TrimPrefix(err.Error(), "sandbox: ")
		if level != sandbox.LevelAuto {
			return usageErr("sandbox %s unavailable: %s; run jas sandbox check", level, why)
		}
		e.setSandbox(sandbox.NewSession(level, sandbox.Spec{}, nil, why), "", sandbox.FallbackNotice(why))
		return nil
	}
	res, err := e.resolveWith(level, tmp, cacheBase)
	if err != nil || res.Notice != "" {
		_ = os.RemoveAll(tmp) // just made and still empty
		tmp = ""
	}
	if err != nil {
		return usageErr("%v; run jas sandbox check", err)
	}
	e.setSandbox(res.Session, tmp, res.Notice)
	return nil
}

// resolveWith builds the session's spec around the private temp folder tmp
// and resolves level against this machine's backends.
func (e *env) resolveWith(level sandbox.Level, tmp, cacheBase string) (sandbox.Resolution, error) {
	spec, err := e.sandboxSpec(tmp, cacheBase)
	if err != nil {
		return sandbox.Resolution{}, fmt.Errorf("sandbox %s unavailable: %w", level, err)
	}
	return sandbox.Resolve(level, spec, backendsFor(spec))
}

// sandboxSpec is the session's spec around the private temp folder tmp.
func (e *env) sandboxSpec(tmp, cacheBase string) (sandbox.Spec, error) {
	userHome, _ := os.UserHomeDir() // "" fails BuildSpec, which names it
	return sandbox.BuildSpec(sandbox.SpecInput{
		Root: e.root, Home: userHome, JasHome: e.home, TempDir: tmp,
		Deny: e.policy.Deny, Writable: e.cfg.SandboxWritable, CacheBase: cacheBase,
	})
}

// setSandbox installs a resolved sandbox. Only a session with a backend
// has a temp folder, so tmp also says whether commands are confined.
func (e *env) setSandbox(s *sandbox.Session, tmp, notice string) {
	e.sandbox, e.sandboxTemp, e.sandboxNotice = s, tmp, notice
	e.policy.Sandbox = nil
	if tmp != "" {
		e.policy.Sandbox = s
	}
}

// removeSandboxTemp deletes a session's private temp folder once the
// session has ended; "" is a no-op.
func removeSandboxTemp(dir string) error {
	if dir == "" {
		return nil
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("sandbox temp folder: %w", err)
	}
	return nil
}

// closeRemoving is close followed by removing the session's private temp
// folder dir.
func closeRemoving(close func(string, int) error, dir string) func(string, int) error {
	if dir == "" {
		return close
	}
	return func(status string, code int) error {
		err := close(status, code)
		if rerr := removeSandboxTemp(dir); rerr != nil {
			return errors.Join(err, rerr)
		}
		return err
	}
}

// openedSandbox is a chat session's resolved sandbox: the private temp
// folder the session owns, its notices, and undo for a session that then
// fails to open.
type openedSandbox struct {
	temp    string
	notices []string
	// undo puts env's previous sandbox back and removes temp. Without it
	// the surviving session's researchers would run under a resolution no
	// session owns, with a temp folder already deleted.
	undo func() error
}

// sandboxSaved is env's sandbox, for putting back.
type sandboxSaved struct {
	session      *sandbox.Session
	temp, notice string
	confine      core.Sandboxer
}

func (e *env) saveSandbox() sandboxSaved {
	return sandboxSaved{e.sandbox, e.sandboxTemp, e.sandboxNotice, e.policy.Sandbox}
}

func (e *env) restoreSandbox(s sandboxSaved) {
	e.sandbox, e.sandboxTemp, e.sandboxNotice, e.policy.Sandbox = s.session, s.temp, s.notice, s.confine
}

// sessionSandbox resolves the sandbox for a chat session about to open.
// The chat's first session takes the resolution made at start, whose
// fallback notice was already printed.
func (b *chatBackend) sessionSandbox() (openedSandbox, error) {
	b.envMu.Lock()
	defer b.envMu.Unlock()
	prev, fresh := b.e.saveSandbox(), b.sandboxFresh
	var notices []string
	if fresh {
		b.sandboxFresh = false
	} else {
		if err := b.e.resolveSandbox(); err != nil {
			return openedSandbox{}, err
		}
		if n := b.e.sandboxNotice; n != "" {
			notices = append(notices, n)
		}
	}
	if s := b.e.sandbox.Summary(); s != "" {
		notices = append(notices, s)
	}
	temp := b.e.sandboxTemp
	undo := func() error {
		b.envMu.Lock()
		defer b.envMu.Unlock()
		if !fresh {
			b.e.restoreSandbox(prev)
		}
		return removeSandboxTemp(temp)
	}
	return openedSandbox{temp: temp, notices: notices, undo: undo}, nil
}

// dropFreshSandbox removes the start resolution's temp folder when no
// session took it (the chat ended before its first session opened).
func (b *chatBackend) dropFreshSandbox() error {
	b.envMu.Lock()
	defer b.envMu.Unlock()
	if !b.sandboxFresh {
		return nil
	}
	b.sandboxFresh = false
	return removeSandboxTemp(b.e.sandboxTemp)
}
