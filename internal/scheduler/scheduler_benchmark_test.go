package scheduler

import (
	"context"
	"fmt"
	"testing"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/workflow"
)

func BenchmarkScheduler(b *testing.B) {
	for _, nodeCount := range []int{20, 100} {
		definition := schedulerBenchmarkDefinition(nodeCount)
		graph, err := dag.Compile(definition)
		if err != nil {
			b.Fatal(err)
		}
		registry := executor.NewRegistry()
		if err := registry.Register(workflow.NodeTypeLLM, executor.ExecutorFunc(func(context.Context, executor.Request) (executor.Result, error) {
			return executor.Result{}, nil
		})); err != nil {
			b.Fatal(err)
		}
		scheduler, err := New(registry, Config{MaxParallelism: 8, QueueCapacity: 8})
		if err != nil {
			b.Fatal(err)
		}

		b.Run(fmt.Sprintf("nodes_%d", nodeCount), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				result, runErr := scheduler.Run(context.Background(), graph, nil)
				if runErr != nil {
					b.Fatal(runErr)
				}
				if len(result.Outputs) != nodeCount {
					b.Fatalf("outputs = %d, want %d", len(result.Outputs), nodeCount)
				}
			}
		})
	}
}

func schedulerBenchmarkDefinition(nodeCount int) workflow.Definition {
	nodes := make([]workflow.Node, nodeCount)
	for index := range nodes {
		nodes[index] = workflow.Node{ID: fmt.Sprintf("node-%04d", index), Type: workflow.NodeTypeLLM}
		if index > 0 {
			nodes[index].DependsOn = []string{nodes[(index-1)/2].ID}
		}
	}
	return workflow.Definition{Name: "scheduler-benchmark", Nodes: nodes}
}
