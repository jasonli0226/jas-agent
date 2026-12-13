package providers

import "sync"

// rejectMemory is embedded by every adapter: it remembers efforts a model
// refused and reports refusals to OnReject.
type rejectMemory struct {
	// OnReject, when set, hears when the endpoint refuses the model id or
	// the reasoning effort; reason is the provider's message.
	OnReject func(kind RejectKind, model, effort, reason string)

	mu       sync.Mutex
	noEffort map[[2]string]bool // model, effort pairs sent without the effort
}

// SkipEffort sends model's requests that ask for effort without one, as
// after the endpoint refused that value. Other values are still sent.
func (r *rejectMemory) SkipEffort(model, effort string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.noEffort == nil {
		r.noEffort = map[[2]string]bool{}
	}
	r.noEffort[[2]string{model, effort}] = true
}

// SetOnReject sets OnReject, for callers that hold the adapter as a Rejecter.
func (r *rejectMemory) SetOnReject(f func(kind RejectKind, model, effort, reason string)) {
	r.OnReject = f
}

func (r *rejectMemory) effortSkipped(model, effort string) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.noEffort[[2]string{model, effort}]
}

func (r *rejectMemory) reject(kind RejectKind, model, effort, body string) {
	if r.OnReject != nil {
		r.OnReject(kind, model, effort, rejectReason(body))
	}
}
