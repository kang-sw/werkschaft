//go:build !darwin && !linux && !windows

package wstasks

import (
	"errors"
	"time"

	"github.com/kang-sw/devenv/internal/wsostelemetry"
)

// otherSource reports every reading as unavailable.
type otherSource struct {
	sampler wsostelemetry.Sampler
}

func newSource() source {
	return &otherSource{sampler: wsostelemetry.NewHostSampler()}
}

func (s *otherSource) host(now time.Time) hostReading {
	return hostReading{aggregate: s.sampler.Sample(now, true)}
}

func (s *otherSource) processes() ([]processReading, error) {
	return nil, errors.ErrUnsupported
}

func (s *otherSource) Close() error { return s.sampler.Close() }
