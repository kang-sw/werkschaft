package wsdashboard

import (
	"context"
	"sync"
)

const convReconcileQueueCap = 1024

// convReconcileQueue keeps decoded rings out of the waiting queue. Overflow
// drops only a read hint; the next session read retries admission.
type convReconcileQueue struct {
	mu      sync.Mutex
	pending map[string]bool
	jobs    chan string
	done    chan struct{}
	cancel  context.CancelFunc
	closed  bool
}

func newConvReconcileQueue(stop <-chan struct{}, reconcile func(context.Context, string) error, fingerprint func(string) (string, error)) *convReconcileQueue {
	ctx, cancel := context.WithCancel(context.Background())
	q := &convReconcileQueue{pending: make(map[string]bool), jobs: make(chan string, convReconcileQueueCap), done: make(chan struct{}), cancel: cancel}
	go func() {
		select {
		case <-stop:
			cancel()
		case <-ctx.Done():
		}
	}()
	go func() {
		defer close(q.done)
		defer cancel()
		// Worker-owned cache: bounded independently of the pending set. Clearing
		// it loses only an optimization and never claims an unreconciled generation.
		generations := make(map[string]string)
		for {
			select {
			case <-ctx.Done():
				return
			case id := <-q.jobs:
				if ctx.Err() != nil {
					return
				}
				generation, err := fingerprint(id)
				if err == nil && generations[id] != generation {
					if err = reconcile(ctx, id); err == nil && ctx.Err() == nil {
						if len(generations) >= convReconcileQueueCap {
							clear(generations)
						}
						generations[id] = generation
					}
				}
				q.mu.Lock()
				delete(q.pending, id)
				q.mu.Unlock()
			}
		}
	}()
	return q
}

func (q *convReconcileQueue) enqueue(id string) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed || q.pending[id] {
		return
	}
	select {
	case q.jobs <- id:
		q.pending[id] = true
	default:
	}
}

func (q *convReconcileQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.cancel()
	q.mu.Unlock()
	<-q.done
}
