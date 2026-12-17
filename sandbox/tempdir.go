package sandbox

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
)

// PrivateTempDir creates a session's own temp folder under the user cache
// dir. It is not under /tmp: the shared temp folder holds other programs'
// sockets (tmux, X11, ssh-agent), so sandboxed commands never get it
// writable, and bwrap hides /tmp behind an empty tmpfs. The caller removes
// the folder when the session ends.
func PrivateTempDir(cacheBase string) (string, error) {
	if cacheBase == "" {
		return "", errors.New("sandbox: no user cache dir for the private temp folder")
	}
	parent := filepath.Join(cacheBase, "jas", "sandbox-tmp")
	if err := os.MkdirAll(parent, 0o700); err != nil {
		return "", fmt.Errorf("sandbox: private temp folder: %w", err)
	}
	dir, err := os.MkdirTemp(parent, "")
	if err != nil {
		return "", fmt.Errorf("sandbox: private temp folder: %w", err)
	}
	return dir, nil
}
