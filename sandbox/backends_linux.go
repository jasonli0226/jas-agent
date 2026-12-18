package sandbox

// Backends lists the backends for spec, strongest first.
func Backends(spec Spec) []Backend {
	return []Backend{newBwrap(), newLandlock(spec)}
}
