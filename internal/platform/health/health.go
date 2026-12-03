// Package health implements liveness and readiness probes with a registry
// of checks. It does not depend on the HTTP framework: it produces a report
// that the transport layer serializes.
package health

import (
	"context"
	"sync"
	"time"
)

// Possible states of a probe or a check.
const (
	StatusOK       = "ok"
	StatusDegraded = "degraded"
)

// Check is a named availability check.
type Check struct {
	Name string
	Fn   func(ctx context.Context) error
}

// CheckResult is the result of an individual check.
type CheckResult struct {
	Status    string `json:"status"`
	LatencyMS int64  `json:"latency_ms"`
	Error     string `json:"error,omitempty"`
}

// Report is the aggregated availability report.
type Report struct {
	Status string                 `json:"status"`
	Checks map[string]CheckResult `json:"checks"`
}

// Registry groups checks and runs them with a common timeout.
type Registry struct {
	timeout time.Duration

	mu     sync.RWMutex
	checks []Check
}

// NewRegistry creates a registry. timeout bounds the execution of the set; if
// it is not positive, a default value is applied.
func NewRegistry(timeout time.Duration) *Registry {
	if timeout <= 0 {
		timeout = 5 * time.Second
	}
	return &Registry{timeout: timeout}
}

// Register adds checks to the registry. It is safe to call before
// exposing the server; using it during service requires synchronization.
func (r *Registry) Register(checks ...Check) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.checks = append(r.checks, checks...)
}

// Report runs the registered checks and aggregates the result.
// They are executed in parallel and the set is bounded by the registry timeout.
// A check that exceeds the limit is marked as degraded.
func (r *Registry) Report(ctx context.Context) Report {
	r.mu.RLock()
	checks := make([]Check, len(r.checks))
	copy(checks, r.checks)
	r.mu.RUnlock()

	ctx, cancel := context.WithTimeout(ctx, r.timeout)
	defer cancel()

	report := Report{
		Status: StatusOK,
		Checks: make(map[string]CheckResult, len(checks)),
	}

	var (
		mu sync.Mutex
		wg sync.WaitGroup
	)
	for _, chk := range checks {
		wg.Add(1)
		go func(chk Check) {
			defer wg.Done()

			start := time.Now()
			err := chk.Fn(ctx)
			result := CheckResult{
				Status:    StatusOK,
				LatencyMS: time.Since(start).Milliseconds(),
			}
			if err != nil {
				result.Status = StatusDegraded
				result.Error = err.Error()
			}

			mu.Lock()
			report.Checks[chk.Name] = result
			if err != nil {
				report.Status = StatusDegraded
			}
			mu.Unlock()
		}(chk)
	}
	wg.Wait()

	return report
}
