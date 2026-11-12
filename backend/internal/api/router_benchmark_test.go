package api

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/reuien/aetherflow/internal/runservice"
)

func BenchmarkAPIHealth(b *testing.B) {
	handler := benchmarkHandler(b)
	b.ReportAllocs()
	for range b.N {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/healthz", nil))
		if response.Code != http.StatusOK {
			b.Fatal(response.Code)
		}
	}
}

func BenchmarkAPISubmitDecode(b *testing.B) {
	handler := benchmarkHandler(b)
	payload := `{"workflow":{"name":"benchmark","input":{"query":"string"},"nodes":[{"id":"answer","type":"llm"}]},"input":{"query":"aetherflow"}}`
	b.ReportAllocs()
	for range b.N {
		request := httptest.NewRequest(http.MethodPost, "/v1/runs", strings.NewReader(payload))
		request.Header.Set("Idempotency-Key", "benchmark")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, request)
		if response.Code != http.StatusAccepted {
			b.Fatalf("status = %d", response.Code)
		}
	}
}

func BenchmarkAPIGetRun(b *testing.B) {
	handler := benchmarkHandler(b)
	b.ReportAllocs()
	for range b.N {
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/v1/runs/run_benchmark", nil))
		if response.Code != http.StatusOK {
			b.Fatal(response.Code)
		}
	}
}

func benchmarkHandler(b *testing.B) http.Handler {
	b.Helper()
	handler, err := New(benchmarkRunService{}, Config{
		MaxRequestBytes: 1 << 20,
		Logger:          slog.New(slog.NewJSONHandler(io.Discard, nil)),
	})
	if err != nil {
		b.Fatal(err)
	}
	return handler
}

type benchmarkRunService struct{}

func (benchmarkRunService) Submit(runservice.SubmitRequest) (runservice.Record, bool, error) {
	return runservice.Record{ID: "run_benchmark"}, true, nil
}

func (benchmarkRunService) Get(string) (runservice.Record, error) {
	return runservice.Record{ID: "run_benchmark"}, nil
}

func (benchmarkRunService) Checkpoints(string) ([]runservice.NodeCheckpoint, error) { return nil, nil }
func (benchmarkRunService) ResumePlan(string) (runservice.ResumePlan, error) {
	return runservice.ResumePlan{}, nil
}
func (benchmarkRunService) PrepareResume(string) (runservice.ResumePreparation, error) {
	return runservice.ResumePreparation{}, nil
}
func (benchmarkRunService) Resume(string) (runservice.ResumePreparation, error) {
	return runservice.ResumePreparation{}, nil
}

func (benchmarkRunService) Cancel(string) error { return nil }
