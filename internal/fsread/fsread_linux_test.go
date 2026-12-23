package fsread

import (
	"os"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

// A /proc file stats as a 0-byte regular file but reads longer, the same
// shape as a file that grew between the stat and the read.
func TestReadRegular_GrewAfterStat(t *testing.T) {
	const p = "/proc/self/status"
	info, err := os.Stat(p)
	if err != nil || !info.Mode().IsRegular() || info.Size() != 0 {
		t.Skipf("%s does not stat as an empty regular file", p)
	}
	_, err = ReadRegular(p, 8)
	if err == nil || !strings.Contains(err.Error(), "larger than 8 bytes") {
		t.Fatalf("want too large, got %v", err)
	}
	b, err := ReadRegular(p, 1<<20)
	assert.NoErr(t, err)
	assert.Eq(t, len(b) > 8, true)
}
