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
	return &EscalationAdapterRegistry{descriptors: []EscalationAdapterDescriptor{
		{Name: "claude_child", Wired: true, Kinds: []EscalationKind{EscalationPendingOperation, EscalationNoticeOnly}},
		// Future adapters retain their local approval paths:
		// Codex: codex_mapper.go:793-822, codex.go:824.
		// ACP: acp_mapper.go:476-566, acp_process.go:470-480.
		// Werk: werk_approval.go:57-79,102-121.
		// Hosted exec: exec_seams.go:179-249, execjob/hosted_launch.go:92-147.
		// The future sidecar classifier supplies a proved narrow retry.
		{Name: "codex", Kinds: []EscalationKind{EscalationPendingOperation}},
		{Name: "acp", Kinds: []EscalationKind{EscalationPendingOperation}},
		{Name: "werk", Kinds: []EscalationKind{EscalationPendingOperation}},
		{Name: "hosted_exec", Kinds: []EscalationKind{EscalationPendingOperation}},
		{Name: "sidecar_auto", Kinds: []EscalationKind{EscalationDeniedOperation}, SupportsRetry: true},
	}}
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
