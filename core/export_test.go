package core

// ChargeTokens exposes chargeTokens to the core_test package.
var ChargeTokens = chargeTokens

func (e *Executor) TaintSnapshot() (bool, []UntrustedHead, string) { return e.taintSnapshot() }
