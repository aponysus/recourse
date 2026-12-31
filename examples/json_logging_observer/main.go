// This example logs one JSON record per completed call.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"sync"

	"github.com/aponysus/recourse/observe"
	"github.com/aponysus/recourse/policy"
	"github.com/aponysus/recourse/retry"
)

type JSONObserver struct {
	observe.BaseObserver
	mu      sync.Mutex
	encoder *json.Encoder
}

var _ observe.Observer = (*JSONObserver)(nil)

func (o *JSONObserver) OnSuccess(_ context.Context, key policy.PolicyKey, tl observe.Timeline) {
	o.write(key, tl)
}

func (o *JSONObserver) OnFailure(_ context.Context, key policy.PolicyKey, tl observe.Timeline) {
	o.write(key, tl)
}

func (o *JSONObserver) write(key policy.PolicyKey, tl observe.Timeline) {
	attempts := make([]map[string]any, 0, len(tl.Attempts))
	for _, attempt := range tl.Attempts {
		attempts = append(attempts, map[string]any{
			"attempt":        attempt.Attempt,
			"outcome_reason": attempt.Outcome.Reason,
			"budget_allowed": attempt.BudgetAllowed,
			"budget_reason":  attempt.BudgetReason,
			"backoff_ms":     attempt.Backoff.Milliseconds(),
		})
	}
	record := map[string]any{
		"policy":        key.String(),
		"attempt_count": len(tl.Attempts),
		"failed":        tl.FinalErr != nil,
		"attempts":      attempts,
	}

	// Concurrent completions share the encoder and its underlying writer.
	o.mu.Lock()
	defer o.mu.Unlock()
	_ = o.encoder.Encode(record)
}

func main() {
	observer := &JSONObserver{encoder: json.NewEncoder(os.Stdout)}
	exec := retry.NewDefaultExecutor(retry.WithObserver(observer))

	attempts := 0
	err := exec.Do(context.Background(), policy.ParseKey("inventory.Check"), func(context.Context) error {
		attempts++
		if attempts == 1 {
			return errors.New("temporary upstream error")
		}
		return nil
	})
	if err != nil {
		os.Exit(1)
	}
}
