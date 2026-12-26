package main

import (
	"fmt"
	"io"
)

// retiredEnv were settings' env vars; a value set in one is ignored.
var retiredEnv = []string{"JAS_CACHED_TOKEN_WEIGHT", "JAS_CACHE_WRITE_WEIGHT"}

// warnRetiredEnv says which retired env vars are set, so a script that sets
// one learns it no longer has an effect.
func warnRetiredEnv(getenv func(string) string, w io.Writer) {
	for _, name := range retiredEnv {
		if getenv(name) != "" {
			fmt.Fprintf(w, "jas: %s is retired and ignored\n", name)
		}
	}
}
