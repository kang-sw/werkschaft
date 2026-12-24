package wsagent

// routerImageInput is optional adapter evidence that a model receives the
// image content of an attachment its explorer reads. known=false means the
// adapter has no evidence for that model. Answers come from static or
// already cached data only: the classifier asks on every classified send,
// so an implementation must never contact a provider or load a catalog.
type routerImageInput interface {
	ReadsImageInput(provider, model string) (reads, known bool)
}

// routerReadsImages requires positive adapter evidence for the explorer's
// resolved model; unknown is false. A connection's ImageMaxBytes is only a
// byte cap for image results and says nothing about the model's input.
func (r *Runner) routerReadsImages(spec SpawnSpec) bool {
	if spec.silent == nil {
		return false
	}
	reg, ok := r.opts.Backends[spec.silent.backend]
	if !ok {
		return false
	}
	b, ok := reg.Backend.(routerImageInput)
	if !ok {
		return false
	}
	reads, known := b.ReadsImageInput(spec.provider, spec.Model)
	return known && reads
}
