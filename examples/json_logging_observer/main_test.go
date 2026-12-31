package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"sync"
	"testing"
	"time"

	"github.com/aponysus/recourse/classify"
	"github.com/aponysus/recourse/observe"
	"github.com/aponysus/recourse/policy"
)

func TestConcurrentCompletions(t *testing.T) {
	var buf bytes.Buffer
	observer := &JSONObserver{encoder: json.NewEncoder(&buf)}
	observer.encoder.SetIndent("", "  ")
	key := policy.ParseKey("inventory.Check")
	err := errors.New("sensitive payload")
	failure := observe.Timeline{
		FinalErr: err,
		Attempts: []observe.AttemptRecord{{
			Err:           err,
			Outcome:       classify.Outcome{Reason: "retryable_error"},
			BudgetReason:  "no_budget",
			BudgetAllowed: true,
			Backoff:       5 * time.Millisecond,
		}},
	}

	const calls = 32
	var wg sync.WaitGroup
	for i := 0; i < calls; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			observer.OnSuccess(context.Background(), key, observe.Timeline{})
			observer.OnFailure(context.Background(), key, failure)
		}()
	}
	wg.Wait()

	if bytes.Contains(buf.Bytes(), []byte(err.Error())) {
		t.Fatal("logged raw error text")
	}
	dec := json.NewDecoder(&buf)
	var failures int
	for i := 0; i < 2*calls; i++ {
		var record struct {
			Policy   string
			Failed   bool
			Count    int `json:"attempt_count"`
			Attempts []struct {
				Reason  string `json:"outcome_reason"`
				Allowed bool   `json:"budget_allowed"`
				Budget  string `json:"budget_reason"`
				Backoff int64  `json:"backoff_ms"`
			}
		}
		if err := dec.Decode(&record); err != nil {
			t.Fatal(err)
		}
		if record.Policy != key.String() || record.Count != len(record.Attempts) {
			t.Fatalf("unexpected record: %+v", record)
		}
		if record.Failed {
			failures++
			if record.Count != 1 {
				t.Fatalf("unexpected attempt count: %d", record.Count)
			}
			a := record.Attempts[0]
			if a.Reason != "retryable_error" || !a.Allowed || a.Budget != "no_budget" || a.Backoff != 5 {
				t.Fatalf("unexpected attempt: %+v", a)
			}
		}
	}
	if failures != calls || dec.Decode(new(any)) != io.EOF {
		t.Fatal("expected one record per completion")
	}
}
