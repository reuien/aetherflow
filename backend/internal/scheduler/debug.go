package scheduler

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/reuien/aetherflow/internal/dag"
	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/workflow"
)

type DebugInput struct {
	NodeID          string         `json:"node_id"`
	Input           map[string]any `json:"input"`
	Upstream        map[string]any `json:"upstream"`
	Skipped         []string       `json:"skipped"`
	ConfirmExternal bool           `json:"confirm_external"`
}

var ErrDebugBusy = errors.New("模型配额不足，请稍后再调试")

// Debug executes one attempt, without a run ID, retry queue or event sink.
func (s *Scheduler) Debug(ctx context.Context, d workflow.Definition, in DebugInput) (output any, skipped bool, err error) {
	g, err := dag.Compile(d)
	if err != nil {
		return nil, false, err
	}
	n, ok := g.Node(in.NodeID)
	if !ok {
		return nil, false, errors.New("找不到调试节点")
	}
	input, err := workflow.PrepareInput(d, in.Input)
	if err != nil {
		return nil, false, err
	}
	skip := map[string]bool{}
	for _, id := range in.Skipped {
		if !slices.Contains(n.DependsOn, id) || skip[id] {
			return nil, false, errors.New("跳过列表只能指定不重复的直接上游")
		}
		skip[id] = true
	}
	for id := range in.Upstream {
		if !slices.Contains(n.DependsOn, id) || skip[id] {
			return nil, false, errors.New("测试数据只能包含未跳过的直接上游")
		}
	}
	for _, id := range n.DependsOn {
		if _, ok := in.Upstream[id]; !ok && !skip[id] {
			return nil, false, fmt.Errorf("请提供上游 %s 的输出或明确标为跳过", id)
		}
	}
	active, selected, err := workflow.SelectedDependencies(n, in.Upstream, skip)
	if err != nil {
		return nil, false, err
	}
	if !selected {
		return nil, true, nil
	}
	external := n.Type == workflow.NodeTypeHTTP || n.Type == workflow.NodeTypeLLM
	if !external && !workflow.IsDataNode(n.Type) && n.Type != workflow.NodeTypeStart && n.Type != workflow.NodeTypeTemplate && n.Type != workflow.NodeTypeOutput {
		return nil, false, errors.New("此类型不能独立调试")
	}
	if external && !in.ConfirmExternal {
		return nil, false, errors.New("请先确认会发起真实外部请求")
	}
	if n.Type == workflow.NodeTypeHTTP && n.Method != "" && !strings.EqualFold(n.Method, "GET") && !strings.EqualFold(n.Method, "HEAD") {
		return nil, false, errors.New("HTTP 调试仅支持 GET 和 HEAD")
	}
	req := resolveInput(input, active, in.Upstream)
	req.Node = n
	if err = bindNodeRequest("", &req); err != nil {
		return nil, false, err
	}
	if n.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, n.Timeout)
		defer cancel()
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	var result executor.Result
	if prepare := s.registry.Admission(n.Type); prepare != nil {
		attempt, _, e := prepare(req)
		if e != nil {
			return nil, false, errors.New("模型请求准备失败，请检查模型与输入配置")
		}
		if attempt == nil {
			return nil, false, ErrDebugBusy
		}
		defer attempt.Release()
		result, err = attempt.Execute(ctx, nil)
	} else {
		result, err = s.registry.Execute(ctx, req)
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	if err != nil && external {
		return nil, false, fmt.Errorf("%s 节点请求失败，请检查目标、授权和网络策略", n.Type)
	}
	return result.Output, false, err
}
