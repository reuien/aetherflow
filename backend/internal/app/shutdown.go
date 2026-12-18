package app

import (
	"context"
	"errors"
	"log/slog"
	"time"
)

type closeStage struct {
	name  string
	close func(context.Context) error
}

// Close in reverse registration order. Reserve a share of the remaining
// budget for subsequent dependencies, including on partial startup failures.
func shutdown(logger *slog.Logger, budget time.Duration, stages []closeStage) error {
	started := time.Now()
	deadline := started.Add(budget)
	var result error
	for i := len(stages) - 1; i >= 0; i-- {
		stage := stages[i]
		start := time.Now()
		remaining := deadline.Sub(start)
		allowance := remaining / time.Duration(i+1)
		if i > 0 && (stage.name == "http" || stage.name == "runs") {
			allowance = remaining / 2
		}
		stageDeadline := start.Add(allowance)
		if remaining <= 0 {
			stageDeadline = deadline
		}
		ctx, cancel := context.WithDeadline(context.Background(), stageDeadline)
		done := make(chan error, 1)
		go func() { done <- stage.close(ctx) }()
		var err error
		select {
		case err = <-done:
		case <-ctx.Done():
			err = ctx.Err()
		}
		cancel()
		elapsed := time.Since(start).Milliseconds()
		if err != nil {
			logger.Error("shutdown stage failed", "stage", stage.name, "duration_ms", elapsed, "timeout", errors.Is(err, context.DeadlineExceeded))
			result = errors.Join(result, err)
		} else {
			logger.Info("shutdown stage completed", "stage", stage.name, "duration_ms", elapsed)
		}
	}
	if !time.Now().Before(deadline) {
		logger.Error("shutdown budget exhausted", "budget_ms", budget.Milliseconds(), "duration_ms", time.Since(started).Milliseconds())
		result = errors.Join(result, context.DeadlineExceeded)
	}
	return result
}
