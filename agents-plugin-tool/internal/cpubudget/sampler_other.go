//go:build !linux && !windows && !darwin

package cpubudget

// Other platforms fail closed until they have process-tree accounting.
func NewProcessGroupSampler(pgid int) (Sampler, error) { return nil, ErrUnsupported }
func NewCgroupSampler(path string) (Sampler, error)    { return nil, ErrUnsupported }
