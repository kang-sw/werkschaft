//go:build !windows && !linux && !darwin

package wsostelemetry

import "time"

type hostSampler struct{}

func NewHostSampler() Sampler { return &hostSampler{} }
func (s *hostSampler) Sample(now time.Time, disk bool) HostSample {
	return HostSample{At: now, Status: StatusUnavailable, Disk: disk, DiskUnavailableReason: DiskUnsupported}
}
func (s *hostSampler) Close() error { return nil }
