package core

import (
	"testing"

	"github.com/jasonli0226/jas-agent/internal/assert"
)

func TestTaint_AddSteerKeepsTaint(t *testing.T) {
	e := &Executor{}
	e.startPrompt("p", false)
	e.Taint(UntrustedHead{Host: "b.example"})
	e.addSteer("s")
	tainted, heads, task := e.taintSnapshot()
	assert.Eq(t, tainted, true)
	assert.Eq(t, len(heads), 1)
	assert.Eq(t, task, "p\n\ns")
}
