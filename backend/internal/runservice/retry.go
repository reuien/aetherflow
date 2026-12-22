package runservice

import (
	"context"
	"crypto/sha256"
	"fmt"

	rt "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

// RetryNode never reopens the failed parent. All callers converge on the same
// child via the repository's unique idempotency key, even across instances.
func (s *Service) RetryNode(ctx context.Context, id, nodeID string) (Record, bool, error) {
	if s.repository == nil || !s.config.ResumeExecutionEnabled {
		return Record{}, false, ErrReconstructionUnavailable
	}
	if _, ok := s.runner.(resumeRuntimeRunner); !ok {
		return Record{}, false, ErrResumeUnsafe
	}
	ctx, cancel := context.WithTimeout(ctx, s.config.PersistenceTimeout)
	defer cancel()
	parent, err := s.repository.Get(ctx, id)
	if err != nil {
		return Record{}, false, persistenceError(err)
	}
	if parent.Record.Status != rt.RunFailed {
		return Record{}, false, ErrRunTerminal
	}
	checkpoints, err := s.reconstructor.Checkpoints(ctx, id)
	if err != nil {
		return Record{}, false, err
	}
	kept := make(map[string]rt.NodeSnapshot)
	outputs := make(map[string]any)
	nodes := make(map[string]workflow.Node)
	for _, n := range parent.Definition.Nodes {
		nodes[n.ID] = n
	}
	failed := false
	for _, c := range checkpoints {
		n := nodes[c.NodeID]
		switch c.Status {
		case rt.NodeSuccess, rt.NodeSkipped:
			kept[n.ID] = rt.NodeSnapshot{Status: c.Status, Attempts: c.Attempts}
			if c.Status == rt.NodeSuccess {
				outputs[n.ID] = c.Output
			}
		case rt.NodeFailed:
			if n.ID != nodeID || len(c.Attempts) == 0 {
				return Record{}, false, ErrResumeUnsafe
			}
			if !retryCandidate(n, c.Attempts) {
				return Record{}, false, ErrResumeUnsafe
			}
			failed = true
		case rt.NodeRunning, rt.NodeRetrying, rt.NodeCancelled:
			if !scheduler.ReadOnlyHTTP(n) && !workflow.IsDataNode(n.Type) && n.Type != workflow.NodeTypeTemplate && n.Type != workflow.NodeTypeStart && n.Type != workflow.NodeTypeOutput {
				return Record{}, false, ErrResumeManualReview
			}
		default:
			return Record{}, false, ErrResumeUnsafe
		}
	}
	if !failed {
		return Record{}, false, ErrResumeUnsafe
	}
	for _, n := range parent.Definition.Nodes {
		old := parent.Record.State.Nodes[n.ID]
		if old.Status == rt.NodeSuccess || old.Status == rt.NodeSkipped {
			if kept[n.ID].Status != old.Status {
				return Record{}, false, ErrCorruptCheckpoint
			}
		}
		if _, ok := kept[n.ID]; ok || n.ID == nodeID {
			for _, dep := range n.DependsOn {
				if _, ok := kept[dep]; !ok {
					return Record{}, false, ErrCorruptCheckpoint
				}
			}
		}
	}
	if ctx.Err() != nil {
		return Record{}, false, ctx.Err()
	}
	return s.submit(SubmitRequest{Source: parent.Record.Source, Definition: parent.Definition, Input: parent.Input, IdempotencyKey: fmt.Sprintf("retry:%x", sha256.Sum256([]byte(id)))}, &retrySeed{id, parent.Version, kept, outputs})
}

type retrySeed struct {
	parent  string
	version int64
	nodes   map[string]rt.NodeSnapshot
	outputs map[string]any
}

func retryCandidate(n workflow.Node, attempts []rt.Attempt) bool {
	if len(attempts) == 0 {
		return false
	}
	a := attempts[len(attempts)-1]
	d := a.Diagnostic
	return a.Status == rt.NodeFailed && d != nil && d.Retryable && (scheduler.ReadOnlyHTTP(n) || n.Type == workflow.NodeTypeLLM && d.HTTPStatus == 429)
}
