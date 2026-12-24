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

func TestTaint_DeliveredSurvivesNextPrompt(t *testing.T) {
	e := &Executor{}
	e.TaintDelivered(UntrustedHead{Source: "research report", Text: "r"})
	e.startPrompt("carrying the report", false)
	tainted, heads, _ := e.taintSnapshot()
	assert.Eq(t, tainted, true)
	assert.Eq(t, len(heads), 1)
	e.startPrompt("second", false)
	assert.Eq(t, e.Tainted(), false)
}

func TestTaint_DeliveredPendingCapped(t *testing.T) {
	e := &Executor{}
	for range maxTaintHeads + 5 {
		e.TaintDelivered(UntrustedHead{Source: "research report", Text: "r"})
	}
	e.startPrompt("p", false)
	_, heads, _ := e.taintSnapshot()
	assert.Eq(t, len(heads), maxTaintHeads)
}
