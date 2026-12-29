# Extending `recourse`

This document describes the extension pattern used by `recourse` and how to plug in custom behavior.

`recourse` is designed so the core stays **stdlib-only** and most behavior is selected by **policy** and resolved via **registries**.

## Extension points

`recourse` supports extension via these interfaces:

- **Classifiers** (`classify.Classifier`): decide whether an attempt outcome is success, retryable, non-retryable, or abort.
- **Budgets** (`budget.Budget`): gate retry and hedge attempts to prevent retry/hedge storms.
- **Hedge triggers** (`hedge.HedgeTrigger`): decide when to spawn hedged attempts.
- **Observers** (`observe.Observer`): receive structured attempt/timeline events.

## Registries

Registries are thread-safe maps from a low-cardinality name (string) to an implementation. Policies typically refer to implementations by name.

At a high level:

1. Create a registry (`classify.NewRegistry()`, `budget.NewRegistry()`).
2. Register your implementation under a name (e.g. `"my_classifier"`).
3. Configure your executor to use that registry.
4. Reference the name from policy (`Retry.ClassifierName`, etc.).

## Writing a custom classifier

Implement:

- `Classify(value any, err error) classify.Outcome`

Guidelines:

- Prefer conservative behavior: if you can’t determine retry safety, return `OutcomeNonRetryable` (or `OutcomeAbort` for cancellation).
- Avoid high-cardinality attributes.
- Treat type mismatches as configuration errors (not retryable).

## Writing a custom budget

Implement:

- `AllowAttempt(ctx, key, attemptIdx, kind, ref) budget.Decision`

Guidelines:

- Keep `AllowAttempt` fast and concurrency-safe.
- Use `ref.Cost` to support weighted backpressure if applicable.
- If you return a `Decision.Release`, it must be safe to call exactly once.

Budget decisions surface on `observe.AttemptRecord` as `BudgetAllowed` and `BudgetReason`. Standard reasons are:

- `"no_budget"`: no budget configured for the call.
- `"budget_not_found"`: policy referenced a budget name not in the registry.
- `"budget_denied"`: budget denied the attempt.
- `"panic_in_budget"`: budget panicked and `RecoverPanics` converted it to a denial.

The base attempt (`attempt=0`) bypasses retry budget checks. Retry budgets apply to retry attempts (`attempt>=1`), and hedge budgets apply to hedge attempts.

### Wiring budgets

Budgets are selected by policy (`Retry.Budget.Name`) and resolved via the executor’s `Budgets` registry:

```go
budgets := budget.NewRegistry()
if err := budgets.Register("tb", budget.NewTokenBucketBudget(100, 50)); err != nil { // capacity=100, refill=50 tokens/sec
	panic(err)
}

exec := retry.NewExecutor(
	retry.WithProvider(provider),
	retry.WithBudgetRegistry(budgets),
)

// In policy:
pol.Retry.Budget = policy.BudgetRef{Name: "tb", Cost: 1}
```

By default, a missing budget name is fail-closed (`MissingBudgetMode=retry.FailureDeny`) and records `"budget_not_found"` in the timeline. Use `retry.WithMissingBudgetMode(retry.FailureAllowUnsafe)` to opt-in to fail-open.

## Writing a custom hedge trigger

Implement:

- `ShouldSpawnHedge(state hedge.HedgeState) (should bool, nextCheckIn time.Duration)`

Guidelines:

- Return a sensible `nextCheckIn` to avoid tight polling.
- Respect `MaxHedges` and don’t spawn multiple hedges in a single evaluation tick.

## Writing a JSON observer

An observer can emit one low-cardinality record when a call succeeds or fails.
Keep the policy key, attempt count, outcome reason and budget decision fields.
Do not include request IDs, user IDs, URLs containing identifiers, payloads or
raw error messages from untrusted input.

    type JSONObserver struct {
        Encoder *json.Encoder
    }

    func (o JSONObserver) write(key policy.PolicyKey, tl observe.Timeline) {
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
        _ = o.Encoder.Encode(map[string]any{
            "policy":        key.String(),
            "attempt_count": len(tl.Attempts),
            "failed":        tl.FinalErr != nil,
            "attempts":      attempts,
        })
    }

    func (o JSONObserver) OnSuccess(_ context.Context, key policy.PolicyKey, tl observe.Timeline) {
        o.write(key, tl)
    }

    func (o JSONObserver) OnFailure(_ context.Context, key policy.PolicyKey, tl observe.Timeline) {
        o.write(key, tl)
    }

The remaining Observer methods can be no-ops when only one record per call is
needed. Use a logger or encoder configured by the application so output routing
and redaction stay outside the retry library.

## Versioning note

This extension surface is stable for the `v1.x` series.
