package fsread

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestReadRegular_ReadsSmallFile(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	assert.NoErr(t, os.WriteFile(p, []byte("hello"), 0o600))
	b, err := ReadRegular(p, 5)
	assert.NoErr(t, err)
	assert.Eq(t, string(b), "hello")
}

func TestReadRegular_MissingIsNotExist(t *testing.T) {
	_, err := ReadRegular(filepath.Join(t.TempDir(), "nope"), 10)
	if !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("err = %v, want fs.ErrNotExist", err)
	}
}

func TestReadRegular_RefusesOversized(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	assert.NoErr(t, os.WriteFile(p, []byte("123456"), 0o600))
	_, err := ReadRegular(p, 5)
	if err == nil || !strings.Contains(err.Error(), "larger than 5 bytes") {
		t.Fatalf("err = %v, want too-large error", err)
	}
}

func TestReadRegular_RefusesDirectory(t *testing.T) {
	_, err := ReadRegular(t.TempDir(), 10)
	if err == nil || !strings.Contains(err.Error(), "not a regular file") {
		t.Fatalf("err = %v, want not-regular error", err)
	}
}
