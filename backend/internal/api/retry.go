package api

import (
	"context"
	"errors"
	"net/http"

	"github.com/reuien/aetherflow/internal/runservice"
)

func (h *Handler) retryNode(w http.ResponseWriter, r *http.Request) {
	var input struct {
		Node string `json:"node_id"`
	}
	if err := decodeStrictJSON(w, r, h.maxRequestBytes, &input); err != nil || input.Node == "" {
		writeError(w, 400, "retry_input", errors.New("请指定失败节点"))
		return
	}
	service, ok := h.service.(interface {
		RetryNode(context.Context, string, string) (runservice.Record, bool, error)
	})
	if !ok {
		writeError(w, 409, "retry_disabled", errors.New("当前服务不支持失败续跑"))
		return
	}
	rec, created, err := service.RetryNode(r.Context(), r.PathValue("id"), input.Node)
	if errors.Is(err, runservice.ErrReconstructionUnavailable) {
		writeError(w, 409, "retry_disabled", errors.New("需要 PostgreSQL 检查点并启用安全恢复执行"))
		return
	}
	if err != nil {
		h.writeServiceError(r, w, err)
		return
	}
	status := 200
	if created {
		status = 202
	}
	w.Header().Set("Location", "/v1/runs/"+rec.ID)
	writeJSON(w, status, submitResponse{Run: rec, Created: created})
}
