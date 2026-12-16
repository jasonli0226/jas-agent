package sandbox

import (
	"crypto/sha256"
	"encoding/hex"
	"path/filepath"
)

const cacheIDLen = 12

// CacheDir is the build-cache folder sandboxed commands in the project at
// root write to instead of the owner's home caches. It is per project, keyed
// by the resolved root, so every spelling of one project shares it and no
// other project's sandboxed commands can poison it.
func CacheDir(base, root string) string {
	sum := sha256.Sum256([]byte(resolve(absClean(root))))
	return filepath.Join(base, "jas", "sandbox-cache", hex.EncodeToString(sum[:])[:cacheIDLen])
}
