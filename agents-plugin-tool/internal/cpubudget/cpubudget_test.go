package cpubudget

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestBreaker(t *testing.T) {
	for _, tc := range []struct {
		name   string
		pct    int
		cfg    Config
		tripAt int
	}{
		{"low", 5, Config{}, -1}, {"high", 200, Config{}, 10}, {"below", 140, Config{}, -1}, {"exact", 150, Config{}, 10}, {"custom", 80, Config{Percent: 75, Window: 3 * time.Second}, 3},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := NewBreaker(tc.cfg)
			start := time.Unix(100, 0)
			got := -1
			for i := 0; i <= 60; i++ {
				trip, ok := b.Observe(start.Add(time.Duration(i)*time.Second), time.Duration(i*tc.pct)*time.Second/100)
				if ok {
					if got != -1 {
						t.Fatal("repeated trip")
					}
					got = i
					if trip.CPUPercent != float64(tc.pct) || trip.Window != time.Duration(i)*time.Second || trip.Elapsed != trip.Window {
						t.Fatalf("%+v", trip)
					}
				}
			}
			if got != tc.tripAt {
				t.Fatalf("trip at %d want %d", got, tc.tripAt)
			}
		})
	}
}
func TestSpikeAndReset(t *testing.T) {
	b := NewBreaker(Config{})
	start := time.Unix(100, 0)
	for i := 0; i < 60; i++ {
		cpu := 10 * time.Second
		if i == 0 {
			cpu = 0
		}
		if _, ok := b.Observe(start.Add(time.Duration(i)*time.Second), cpu); ok {
			t.Fatal("spike tripped")
		}
	}
	b = NewBreaker(Config{})
	for i := 0; i < 10; i++ {
		b.Observe(start.Add(time.Duration(i)*time.Second), time.Duration(i)*2*time.Second)
	}
	if _, ok := b.Observe(start.Add(10*time.Second), 0); ok {
		t.Fatal("reset tripped")
	}
}

type fakeClock struct {
	now     time.Time
	ticks   chan time.Time
	stopped bool
}

func (c *fakeClock) Now() time.Time                 { return c.now }
func (c *fakeClock) NewTicker(time.Duration) Ticker { return c }
func (c *fakeClock) C() <-chan time.Time            { return c.ticks }
func (c *fakeClock) Stop()                          { c.stopped = true }

type fakeSampler struct {
	n         int
	transient bool
	gone      bool
}

func (s *fakeSampler) CPUTime() (time.Duration, error) {
	s.n++
	if s.gone {
		return 0, ErrTreeGone
	}
	if s.transient && s.n == 4 {
		return 0, errors.New("transient")
	}
	return time.Duration(s.n-1) * 2 * time.Second, nil
}
func TestWatch(t *testing.T) {
	for _, mode := range []string{"trip", "cancel", "gone"} {
		t.Run(mode, func(t *testing.T) {
			c := &fakeClock{now: time.Unix(100, 0), ticks: make(chan time.Time, 12)}
			for i := 1; i <= 12; i++ {
				c.ticks <- c.now.Add(time.Duration(i) * time.Second)
			}
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			s := &fakeSampler{transient: true, gone: mode == "gone"}
			count := 0
			if mode == "cancel" {
				cancel()
			}
			err := Watch(ctx, Config{}, s, c, func(trip Trip) {
				count++
				if trip.Elapsed != 10*time.Second {
					t.Fatal(trip)
				}
			})
			if mode == "trip" {
				if err != nil || count != 1 || !c.stopped || s.n != 11 {
					t.Fatalf("%v %d %+v", err, count, s)
				}
			} else if count != 0 || err == nil {
				t.Fatalf("%v %d", err, count)
			}
		})
	}
}

type failingSampler struct{ calls int }

func (s *failingSampler) CPUTime() (time.Duration, error) {
	s.calls++
	return 0, errors.New("accounting denied")
}

func TestWatchPersistentSamplingErrors(t *testing.T) {
	c := &fakeClock{now: time.Unix(100, 0), ticks: make(chan time.Time, maxSamplingErrors)}
	for i := 1; i <= maxSamplingErrors; i++ {
		c.ticks <- c.now.Add(time.Duration(i) * time.Second)
	}
	s := &failingSampler{}
	err := Watch(context.Background(), Config{}, s, c, func(Trip) { t.Fatal("error reported as CPU trip") })
	if !errors.Is(err, ErrAccountingUnavailable) || s.calls != maxSamplingErrors || !c.stopped {
		t.Fatalf("err=%v calls=%d stopped=%v", err, s.calls, c.stopped)
	}
}
