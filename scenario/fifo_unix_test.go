//go:build unix

package scenario

import "syscall"

func mkfifo(path string) error { return syscall.Mkfifo(path, 0o644) }
