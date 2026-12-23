// Package fsread reads repository-controlled files with a type and size bound.
package fsread

import (
	"fmt"
	"io"
	"os"
)

// ReadRegular reads path, refusing anything but a regular file before opening
// it (a FIFO would block open forever) and any file over max bytes (a huge or
// sparse file would exhaust memory). Errors from os.Stat are returned as is,
// so errors.Is(err, fs.ErrNotExist) still works for a missing file.
func ReadRegular(path string, max int64) ([]byte, error) {
	info, err := os.Stat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	if info.Size() > max {
		return nil, tooLarge(path, max)
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, max+1))
	if err != nil {
		return nil, err
	}
	if int64(len(b)) > max { // grew after the stat
		return nil, tooLarge(path, max)
	}
	return b, nil
}

func tooLarge(path string, max int64) error {
	return fmt.Errorf("%s is larger than %d bytes", path, max)
}
