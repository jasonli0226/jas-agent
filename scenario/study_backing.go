package scenario

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/jasonli0226/jas-agent/core"
)

// ReadSet holds the policy-resolved absolute paths the study actually read.
type ReadSet map[string]bool

const maxEvidenceBytes = 1 << 20

// shellMeta are refused outright: a command that survives the backing check
// still runs under the user's shell, so nothing may chain, redirect or
// substitute. "&&" is handled separately and a lone "&" is refused here.
var shellMeta = []string{"|", ";", ">", "<", "`", "$", "&", "\n", "\r"}

// NormalizeLine reduces a repo line to the command text it shows: trimmed,
// without one leading shell prompt, without enclosing backticks.
func NormalizeLine(s string) string {
	s = strings.TrimSpace(s)
	if s != "" && (s[0] == '$' || s[0] == '>') {
		s = strings.TrimLeft(s[1:], " ")
	}
	if len(s) >= 2 && s[0] == '`' && s[len(s)-1] == '`' {
		s = s[1 : len(s)-1]
	}
	return strings.TrimSpace(s)
}

func parseEvidence(ev string) (path string, line int, ok bool) {
	i := strings.LastIndex(ev, ":")
	if i <= 0 {
		return "", 0, false
	}
	n, err := strconv.Atoi(ev[i+1:])
	if err != nil || n < 1 {
		return "", 0, false
	}
	return ev[:i], n, true
}

// checkCommand accepts a model-proposed command only when it is a known
// command or every part appears on a cited line of a file the study read.
// The error text is returned to the model on retry.
func checkCommand(cmd string, evidence []string, known map[string]bool, read ReadSet, p core.ExecPolicy, allowAnd bool) error {
	if known[cmd] {
		return nil
	}
	parts := []string{cmd}
	if allowAnd {
		parts = strings.Split(cmd, " && ")
	} else if strings.Contains(cmd, "&&") {
		return fmt.Errorf("command %q: not allowed: && (propose one command per entry)", cmd)
	}
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if allowAnd && len(parts) > 1 && known[part] {
			continue
		}
		if part == "" {
			return fmt.Errorf("command %q has an empty part", cmd)
		}
		for _, m := range shellMeta {
			if strings.Contains(part, m) {
				return fmt.Errorf("command %q: not allowed: %s (shell syntax is refused)", cmd, strings.TrimSpace(m))
			}
		}
		if err := backed(part, evidence, read, p); err != nil {
			return err
		}
	}
	return nil
}

func backed(part string, evidence []string, read ReadSet, p core.ExecPolicy) error {
	if len(evidence) == 0 {
		return fmt.Errorf("command %q has no evidence: cite path:line of a file you read", part)
	}
	var lastErr error
	for _, ev := range evidence {
		path, n, ok := parseEvidence(ev)
		if !ok {
			lastErr = fmt.Errorf("evidence %q needs path:line (line >= 1)", ev)
			continue
		}
		line, err := evidenceLine(path, n, read, p)
		if err != nil {
			lastErr = err
			continue
		}
		if containsAtBoundaries(NormalizeLine(line), part) {
			return nil
		}
		lastErr = fmt.Errorf("command %q is not on %s:%d", part, path, n)
	}
	return lastErr
}

func evidenceLine(path string, n int, read ReadSet, p core.ExecPolicy) (string, error) {
	resolved, err := p.ResolveRead(path)
	if err != nil {
		if core.IsDenied(err) {
			return "", fmt.Errorf("evidence %s:%d: path denied by policy", path, n)
		}
		return "", fmt.Errorf("evidence file %s was not read", path)
	}
	if !read[resolved] {
		return "", fmt.Errorf("evidence file %s was not read", path)
	}
	if !insideRoot(resolved, p.Root) {
		return "", fmt.Errorf("evidence file %s is outside the repo", path)
	}
	if p.Denied(resolved) {
		return "", fmt.Errorf("evidence %s:%d: path denied by policy", path, n)
	}
	f, err := os.Open(resolved)
	if err != nil {
		return "", fmt.Errorf("evidence file %s could not be opened", path)
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxEvidenceBytes))
	if err != nil {
		return "", fmt.Errorf("evidence file %s could not be read", path)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if n > len(lines) {
		return "", fmt.Errorf("evidence %s:%d is past the end of the file (%d lines)", path, n, len(lines))
	}
	return lines[n-1], nil
}

// containsAtBoundaries requires cmd to stand alone in line, so a benign line
// such as "rm -rf ~/.cache/x" cannot back the truncated "rm -rf ~/".
func containsAtBoundaries(line, cmd string) bool {
	for off := 0; off <= len(line)-len(cmd); {
		i := strings.Index(line[off:], cmd)
		if i < 0 {
			return false
		}
		start, end := off+i, off+i+len(cmd)
		if (start == 0 || isBoundary(line[start-1])) && (end == len(line) || isBoundary(line[end])) {
			return true
		}
		off = start + 1
	}
	return false
}

// isBoundary also admits a backtick: inline code spans delimit commands in prose.
func isBoundary(b byte) bool { return b == ' ' || b == '\t' || b == '`' }

// insideRoot keeps evidence to the repo: a path ResolveRead accepted only
// through a read root (profile skills, memory, absolute paths) never counts.
func insideRoot(resolved, root string) bool {
	r, err := filepath.EvalSymlinks(root)
	if err != nil {
		return false
	}
	return resolved == r || strings.HasPrefix(resolved, r+string(filepath.Separator))
}
