//go:build unix

package fsread

import (
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestReadRegular_FIFOFailsFast(t *testing.T) {
	p := filepath.Join(t.TempDir(), "fifo")
	assert.NoErr(t, syscall.Mkfifo(p, 0o600))
	done := make(chan error, 1)
	go func() {
		_, err := ReadRegular(p, 10)
		done <- err
	}()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "not a regular file") {
			t.Fatalf("err = %v, want not-regular error", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("ReadRegular blocked on a FIFO")
	}
}
