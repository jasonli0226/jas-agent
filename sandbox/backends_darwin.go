package sandbox

// Backends lists the backends for spec, strongest first.
func Backends(Spec) []Backend {
	return []Backend{newSeatbelt()}
}
