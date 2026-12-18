package sandbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
)

const (
	// helperArg is the hidden subcommand jas re-executes itself with to
	// confine a command under Landlock.
	helperArg = "__sandbox"
	// scopeOnlyArg makes the helper apply only the signal and abstract
	// socket scopes, no file rules: bwrap confines the files already.
	scopeOnlyArg = "--scope-only"
	// specEnv carries the JSON Spec to the helper, which removes it before
	// exec so the command never sees it.
	specEnv = "JAS_SANDBOX_SPEC"
	// helperFailExit is the shell's "cannot execute" status: the helper
	// failed and the command never ran.
	helperFailExit = 126
	// maxRuleDepth bounds the descent towards deny folders; paths deeper
	// than this are refused rather than walked.
	maxRuleDepth = 64
	// landlockScopeABI scopes signals and abstract UNIX sockets;
	// landlockUnixABI controls connects to pathname UNIX sockets.
	landlockScopeABI = 6
	landlockUnixABI  = 9
)

// landlockDevFiles are granted read-write so ordinary redirections work;
// device ioctls on them stay refused.
var landlockDevFiles = []string{"/dev/null", "/dev/tty", "/dev/zero", "/dev/random", "/dev/urandom"}

// landlockHiddenDevs are withheld like deny folders: /dev/pts holds every
// other terminal's follower, and reading one races its shell for keystrokes
// (a sudo password) while writing one types into it. Commands run on pipes,
// so they need no terminal of their own there.
var landlockHiddenDevs = []string{"/dev/pts"}

var errLandlockDenyInRoot = errors.New("landlock: a deny folder is inside the project root, or the root is inside one; Landlock cannot hide a folder inside a tree it grants")

// landlockRules are the paths the helper grants. Landlock grants are
// recursive and cannot be taken back, so none of them may be, contain or
// sit inside a deny folder, in either its spelled or resolved form.
// UnixDirs may also connect to pathname UNIX sockets: only the root and
// the temp folder, so sockets the project creates work while the D-Bus
// session bus or ssh-agent stay out of reach.
type landlockRules struct {
	RODirs, ROFiles, RWDirs, RWFiles []string
	UnixDirs                         []string
	// Deny is every deny folder, spelled and resolved, that the grants
	// were checked against; the helper re-checks each opened path with it.
	Deny []string
}

// buildLandlockRules lists the grants for spec as the tree is now. Read
// access covers everything except the deny folders: for each folder on
// the path from / down to a deny folder, every child but the next step
// down is granted, never the folder itself. Entries created later in
// those folders stay unreadable for the command.
func buildLandlockRules(spec Spec) (landlockRules, error) {
	if spec.DenyInRoot {
		return landlockRules{}, errLandlockDenyInRoot
	}
	deny := slices.Clone(landlockHiddenDevs)
	for _, d := range spec.DenyDirs {
		if !filepath.IsAbs(d) {
			return landlockRules{}, fmt.Errorf("landlock: deny folder %q is not absolute", d)
		}
		// Resolved again at command start: a symlink created on an
		// ancestor since the session began must not unhide the folder.
		deny = appendNew(deny, filepath.Clean(d))
		deny = appendNew(deny, resolve(d))
	}
	r := landlockRules{Deny: deny}
	w := ruleWalk{deny: deny, rules: &r, visited: map[string]bool{"/": true}}
	if err := w.list("/", 0); err != nil {
		return landlockRules{}, err
	}
	for _, p := range writableRoots(spec.Writable) {
		fi, err := os.Stat(p)
		if err != nil {
			continue
		}
		if fi.IsDir() {
			r.RWDirs = appendNew(r.RWDirs, p)
		} else {
			r.RWFiles = appendNew(r.RWFiles, p)
		}
	}
	for _, p := range []string{spec.Root, spec.TempDir} {
		// Only the root and temp folder themselves are granted, however
		// the writable list spells or nests them.
		if p == "" {
			continue
		}
		p = filepath.Clean(p)
		if fi, err := os.Stat(p); err == nil && fi.IsDir() && slices.ContainsFunc(r.RWDirs, func(d string) bool { return within(d, p) }) {
			r.UnixDirs = appendNew(r.UnixDirs, p)
		}
	}
	for _, p := range landlockDevFiles {
		if _, err := os.Stat(p); err == nil {
			r.RWFiles = appendNew(r.RWFiles, p)
		}
	}
	if err := checkLandlockRules(r, deny); err != nil {
		return landlockRules{}, err
	}
	return r, nil
}

// writableRoots drops each writable path inside another one: it adds no
// access, and the inner path's parent is writable, so a command could swap
// it for a symlink to a deny folder between the check and the grant.
func writableRoots(writable []string) []string {
	var out []string
	cleaned := make([]string, len(writable))
	for i, w := range writable {
		cleaned[i] = filepath.Clean(w)
	}
	for _, w := range cleaned {
		if !insideAny(cleaned, w) {
			out = appendNew(out, w)
		}
	}
	return out
}

type ruleWalk struct {
	deny    []string
	rules   *landlockRules
	visited map[string]bool
}

// list grants dir's children, descending into those on the way to a deny
// folder. Children are judged on both their spelled and resolved paths: a
// grant opens the path following symlinks, so a link to ~/.ssh, or to an
// ancestor of it, would grant the folder itself.
func (w *ruleWalk) list(dir string, depth int) error {
	if depth > maxRuleDepth {
		return fmt.Errorf("landlock: %s is nested too deep to grant around", dir)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		// An unlistable folder gets no grants below it: less access, never
		// more.
		return nil
	}
	for _, e := range entries {
		p := filepath.Join(dir, e.Name())
		res, err := filepath.EvalSymlinks(p)
		if err != nil || w.inDeny(p) || w.inDeny(res) {
			continue
		}
		fi, err := os.Stat(res)
		if err != nil {
			continue
		}
		if w.ancestor(p) || w.ancestor(res) {
			if !fi.IsDir() || w.visited[res] {
				continue
			}
			w.visited[res] = true
			if err := w.list(p, depth+1); err != nil {
				return err
			}
			continue
		}
		if fi.IsDir() {
			w.rules.RODirs = append(w.rules.RODirs, p)
		} else {
			w.rules.ROFiles = append(w.rules.ROFiles, p)
		}
	}
	return nil
}

// inDeny reports whether p is a deny folder or inside one.
func (w *ruleWalk) inDeny(p string) bool {
	return slices.ContainsFunc(w.deny, func(d string) bool { return within(d, p) })
}

// ancestor reports whether p strictly contains a deny folder.
func (w *ruleWalk) ancestor(p string) bool {
	return slices.ContainsFunc(w.deny, func(d string) bool { return within(p, d) })
}

// checkLandlockRules re-checks the invariant on the finished list, on
// spelled and resolved paths, so no grant on or above a deny folder can
// reach the kernel whatever path built the list.
func checkLandlockRules(r landlockRules, deny []string) error {
	for _, p := range slices.Concat(r.RODirs, r.ROFiles, r.RWDirs, r.RWFiles) {
		res, err := filepath.EvalSymlinks(p)
		if err != nil {
			res = p
		}
		if hit := slices.Concat(overlaps(p, deny), overlaps(res, deny)); len(hit) > 0 {
			return fmt.Errorf("landlock: grant on %s would expose deny folder %s", p, hit[0])
		}
	}
	return nil
}

func specJSON(spec Spec) (string, error) {
	b, err := json.Marshal(spec)
	if err != nil {
		return "", fmt.Errorf("landlock: encode spec: %w", err)
	}
	return string(b), nil
}
