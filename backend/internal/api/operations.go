package api

import (
	"context"
	"github.com/reuien/aetherflow/internal/runservice"
	"net/http"
	"time"
)

func (handler *Handler) ready(writer http.ResponseWriter, request *http.Request) {
	ctx, cancel := context.WithTimeout(request.Context(), 2*time.Second)
	defer cancel()
	check := handler.readiness
	if check == nil {
		if service, ok := handler.service.(interface{ Ready(context.Context) error }); ok {
			check = service.Ready
		}
	}
	if check != nil {
		if err := check(ctx); err != nil {
			writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "not_ready"})
			return
		}
	}
	writeJSON(writer, http.StatusOK, map[string]string{"status": "ready"})
}
func (handler *Handler) status(writer http.ResponseWriter, _ *http.Request) {
	service, ok := handler.service.(interface {
		Stats() runservice.OperationalStats
	})
	if !ok {
		writeJSON(writer, http.StatusServiceUnavailable, map[string]string{"status": "unavailable"})
		return
	}
	writeJSON(writer, http.StatusOK, service.Stats())
}
