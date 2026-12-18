package api

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/workflow"
)

func (h *Handler) debugNode(w http.ResponseWriter, r *http.Request) {
	if h.debugger == nil {
		writeError(w, 503, "debug_disabled", errors.New("调试服务未启用"))
		return
	}
	select {
	case h.debugSlots <- struct{}{}:
		defer func() { <-h.debugSlots }()
	default:
		writeError(w, 429, "debug_busy", errors.New("调试并发已满，请稍后重试"))
		return
	}
	var payload struct {
		Workflow json.RawMessage `json:"workflow"`
		scheduler.DebugInput
	}
	if err := decodeStrictJSON(w, r, h.maxRequestBytes, &payload); err != nil {
		writeError(w, 400, "debug_input", err)
		return
	}
	d, err := workflow.Parse(payload.Workflow, workflow.FormatJSON)
	if err != nil {
		writeError(w, 400, "debug_definition", err)
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()
	output, skip, err := h.debugger.Debug(ctx, d, payload.DebugInput)
	if err != nil {
		status := 422
		if errors.Is(err, scheduler.ErrDebugBusy) {
			status = 429
		}
		if errors.Is(err, context.DeadlineExceeded) {
			status = 504
			err = errors.New("节点调试超时，请检查节点超时设置和外部服务")
		}
		writeError(w, status, "debug_failed", err)
		return
	}
	preview, err := executor.DebugPreview(output)
	if err != nil {
		writeError(w, 422, "debug_preview", errors.New("无法预览输出，请将结果限制在 512 KiB 内"))
		return
	}
	status := "SUCCESS"
	if skip {
		status = "SKIPPED"
	}
	writeJSON(w, 200, map[string]any{"status": status, "output": preview})
}
