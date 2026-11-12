package dag

import (
	"fmt"
	"testing"

	"github.com/reuien/aetherflow/internal/workflow"
)

func BenchmarkCompile(b *testing.B) {
	for _, nodeCount := range []int{20, 100, 1000} {
		definition := layeredDefinition(nodeCount)
		b.Run(fmt.Sprintf("nodes_%d", nodeCount), func(b *testing.B) {
			b.ReportAllocs()
			for range b.N {
				if _, err := Compile(definition); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

func layeredDefinition(nodeCount int) workflow.Definition {
	nodes := make([]workflow.Node, nodeCount)
	for index := range nodes {
		nodes[index] = workflow.Node{
			ID:   fmt.Sprintf("node-%04d", index),
			Type: workflow.NodeTypeLLM,
		}
		if index > 0 {
			nodes[index].DependsOn = []string{nodes[(index-1)/2].ID}
		}
	}
	return workflow.Definition{Name: "benchmark", Nodes: nodes}
}
