//go:build unix

package main

import (
	"syscall"
	"testing"
	"time"
)

// A closed terminal sends SIGHUP; unhandled, it kills jas before the
// session log gets session_ended.
func TestSignalContext_CancelsOnShutdownSignals(t *testing.T) {
	for _, sig := range []syscall.Signal{syscall.SIGHUP, syscall.SIGTERM, syscall.SIGINT} {
		t.Run(sig.String(), func(t *testing.T) {
			ctx, stop := signalContext()
			defer stop()
			if err := syscall.Kill(syscall.Getpid(), sig); err != nil {
				t.Fatal(err)
			}
			select {
			case <-ctx.Done():
			case <-time.After(5 * time.Second):
				t.Fatalf("%v did not cancel the context", sig)
			}
		})
	}
}
