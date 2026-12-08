package wsdashboard

// EndpointProvider supplies the owning daemon's immutable endpoint. A false
// result leaves standalone callers and early startup on file discovery.
type EndpointProvider func() (Endpoint, bool)

// ReadEndpointFrom uses daemon memory when available. File discovery always
// validates metadata, so standalone callers observe successor publication.
func ReadEndpointFrom(dir string, provider EndpointProvider) (Endpoint, error) {
	if provider != nil {
		if ep, ok := provider(); ok {
			return ep, nil
		}
	}
	return ReadEndpoint(dir)
}
