package frontendcontract

import (
	"runtime"
	"sync"
)

// ParseAll uses at most four parsers concurrently. Sources and results live only
// for this check; there is no disk cache or unbounded background worker pool.
func ParseAll(units []Unit) ([]*Parsed, []error) {
	parsed := make([]*Parsed, len(units))
	failures := make([]error, len(units))
	workers := min(4, runtime.GOMAXPROCS(0), len(units))
	jobs := make(chan int)
	var group sync.WaitGroup
	for i := 0; i < workers; i++ {
		group.Add(1)
		go func() {
			defer group.Done()
			for i := range jobs {
				parsed[i], failures[i] = Parse(units[i])
			}
		}()
	}
	for i := range units {
		jobs <- i
	}
	close(jobs)
	group.Wait()
	var out []*Parsed
	var errors []error
	for i := range parsed {
		if failures[i] != nil {
			errors = append(errors, failures[i])
		} else {
			out = append(out, parsed[i])
		}
	}
	return out, errors
}
