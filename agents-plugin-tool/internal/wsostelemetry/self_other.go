//go:build !windows && !linux && !darwin

package wsostelemetry

import "os"

type unsupportedSelfCollector struct{ closed bool }

func NewSelfCollector() SelfCollector                              { return &unsupportedSelfCollector{} }
func (s *unsupportedSelfCollector) Capabilities() SelfCapabilities { return SelfCapabilities{} }
func (s *unsupportedSelfCollector) Read() (SelfReading, error) {
	if s.closed {
		return SelfReading{}, os.ErrClosed
	}
	return SelfReading{}, nil
}
func (s *unsupportedSelfCollector) Close() error { s.closed = true; return nil }
