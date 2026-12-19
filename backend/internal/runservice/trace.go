package runservice

import (
	"crypto/sha256"
	"fmt"

	"github.com/reuien/aetherflow/internal/dag"
	rt "github.com/reuien/aetherflow/internal/runtime"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

func reference(s string) string { return fmt.Sprintf("%.8x", sha256.Sum256([]byte(s))) }

func (s *Service) tracedSink(name, owner string, g *dag.Graph) notificationSink {
	types := make(map[string]workflow.NodeType, g.Len())
	for _, id := range g.TopologicalOrder() {
		n, _ := g.Node(id)
		types[id] = n.Type
	}
	return notificationSink{service: s, resumeOwner: owner, workflowID: reference(name), types: types}
}

func sanitizeAttempts(attempts []rt.Attempt) {
	for i, a := range attempts {
		if a.Diagnostic != nil {
			attempts[i].Error = a.Diagnostic.Message
		} else if a.Error != "" {
			attempts[i].Error = "节点执行未完成"
		}
	}
}

func (sink notificationSink) trace(e *rt.RuntimeEvent) Event {
	item := Event{RunID: e.RunID, NodeID: e.NodeID, Type: string(e.Type), Status: string(e.Status), Stage: "execute"}
	if len(e.Attempts) > 0 {
		e.Attempts = append([]rt.Attempt(nil), e.Attempts...)
		sanitizeAttempts(e.Attempts)
		a := e.Attempts[len(e.Attempts)-1]
		item.Attempt = a.Number
		item.Diagnostic = a.Diagnostic
		item.DurationMS = a.DurationMS
	}
	if e.Type == rt.EventQuotaDeferred {
		item.Stage = "admission"
		item.Diagnostic = nil
	}
	if e.Type == rt.EventNodeCancelled {
		item.Diagnostic = &rt.Diagnostic{Code: "CANCELLED", Stage: "cancel", Message: "执行已取消", Hint: "检查取消来源"}
	}
	if e.Type == rt.EventQuotaExpired {
		item.Diagnostic = &rt.Diagnostic{Code: "RATE_LIMIT", Stage: "admission", Message: "模型配额等待超时", Hint: "检查配额和并发设置"}
	}
	if e.Type == rt.EventNodeSkipped {
		item.Stage = "schedule"
	}
	code := ""
	status := 0
	if d := item.Diagnostic; d != nil {
		code = d.Code
		status = d.HTTPStatus
		item.Stage = d.Stage
		e.Error = d.Message
	} else if e.Error != "" {
		e.Error = "节点执行未完成"
	}
	sink.service.config.Logger.Info("node event", "run_id", e.RunID, "workflow_id", sink.workflowID, "node_ref", reference(e.NodeID), "node_type", string(sink.types[e.NodeID]), "stage", item.Stage, "event", item.Type, "status", item.Status, "attempt", item.Attempt, "error_code", code, "http_status", status, "duration_ms", item.DurationMS)
	return item
}

func finishDiagnostic(r *Record, err error) {
	for _, v := range r.State.Nodes {
		sanitizeAttempts(v.Attempts)
	}
	if err == nil {
		return
	}
	if r.State.Diagnostic == nil {
		r.State.Diagnostic = scheduler.Diagnose(err, workflow.Node{}, r.ID)
	}
	r.Error = r.State.Diagnostic.Message
}
