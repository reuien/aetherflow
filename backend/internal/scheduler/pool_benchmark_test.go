package scheduler

import (
	"context"
	"strconv"
	"sync/atomic"
	"testing"

	"github.com/reuien/aetherflow/internal/executor"
)

func BenchmarkWorkerPoolRoundTrip(b *testing.B) {
	pool, err := NewPool(context.Background(), 8, 64)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(pool.Close)
	task := Task{ID: "benchmark", Execute: func(context.Context) (executor.Result, error) {
		return executor.Result{Output: "ok"}, nil
	}}

	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		completion, submitErr := pool.Submit(context.Background(), task)
		if submitErr != nil {
			b.Fatal(submitErr)
		}
		if result := <-completion; result.Err != nil {
			b.Fatal(result.Err)
		}
	}
}

func BenchmarkWorkerPoolParallel(b *testing.B) {
	pool, err := NewPool(context.Background(), 8, 256)
	if err != nil {
		b.Fatal(err)
	}
	b.Cleanup(pool.Close)
	var sequence atomic.Uint64

	b.ReportAllocs()
	b.ResetTimer()
	b.RunParallel(func(parallel *testing.PB) {
		for parallel.Next() {
			task := Task{ID: strconv.FormatUint(sequence.Add(1), 10), Execute: func(context.Context) (executor.Result, error) {
				return executor.Result{}, nil
			}}
			completion, submitErr := pool.Submit(context.Background(), task)
			if submitErr != nil {
				b.Error(submitErr)
				return
			}
			if result := <-completion; result.Err != nil {
				b.Error(result.Err)
				return
			}
		}
	})
}
