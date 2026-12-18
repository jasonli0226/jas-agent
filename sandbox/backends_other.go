//go:build !linux && !darwin

package sandbox

// Backends is empty: no backend confines commands on this OS yet.
func Backends(Spec) []Backend { return nil }
