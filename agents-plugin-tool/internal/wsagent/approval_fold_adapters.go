package wsagent

import "fmt"

type EscalationAdapter interface {
	Submit(EscalationSubmission) error
}
type EscalationAdapterDescriptor struct {
	Name          string
	Wired         bool
	Kinds         []EscalationKind
	SupportsRetry bool
}
type EscalationAdapterRegistry struct{ descriptors []EscalationAdapterDescriptor }

func DefaultEscalationAdapterRegistry() *EscalationAdapterRegistry {
	r := &EscalationAdapterRegistry{}
	for _, backend := range builtinRegistrations() {
		if descriptor := backend.reg.EscalationAdapter; descriptor != nil {
			r.descriptors = append(r.descriptors, descriptor())
		}
	}
	r.descriptors = append(r.descriptors,
		EscalationAdapterDescriptor{Name: "hosted_exec", Kinds: []EscalationKind{EscalationPendingOperation}},
		EscalationAdapterDescriptor{Name: "sidecar_auto", Kinds: []EscalationKind{EscalationDeniedOperation}, SupportsRetry: true},
	)
	return r
}
func (r *EscalationAdapterRegistry) Descriptors() []EscalationAdapterDescriptor {
	out := make([]EscalationAdapterDescriptor, len(r.descriptors))
	for i, d := range r.descriptors {
		d.Kinds = append([]EscalationKind(nil), d.Kinds...)
		out[i] = d
	}
	return out
}
func (r *EscalationAdapterRegistry) Lookup(name string) (EscalationAdapterDescriptor, bool) {
	for _, d := range r.Descriptors() {
		if d.Name == name {
			return d, true
		}
	}
	return EscalationAdapterDescriptor{}, false
}
func (r *EscalationAdapterRegistry) Adapter(name string, b *RootEscalationBroker) (EscalationAdapter, error) {
	d, ok := r.Lookup(name)
	if !ok || !d.Wired || b == nil {
		return nil, fmt.Errorf("escalation adapter %q unavailable", name)
	}
	return escalationBrokerAdapter{broker: b, descriptor: d}, nil
}

type escalationBrokerAdapter struct {
	broker     *RootEscalationBroker
	descriptor EscalationAdapterDescriptor
}

func (a escalationBrokerAdapter) Submit(sub EscalationSubmission) error {
	for _, kind := range a.descriptor.Kinds {
		if sub.Kind == kind {
			return a.broker.Submit(sub)
		}
	}
	return fmt.Errorf("escalation adapter %q does not support %q", a.descriptor.Name, sub.Kind)
}
