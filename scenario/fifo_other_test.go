//go:build !unix

package scenario

import "errors"

func mkfifo(string) error { return errors.New("unsupported") }
