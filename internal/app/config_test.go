package app

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLoadConfigUsesLocalDefaults(t *testing.T) {
	t.Parallel()
	config, err := LoadConfig(func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if config.Address != "127.0.0.1:8080" || config.DeepSeekModel != "deepseek-flash" {
		t.Fatalf("LoadConfig() = %+v", config)
	}
	if config.MaxRuns != 1_000 || config.MaxConcurrentRuns != 16 || config.MaxParallelism != 8 {
		t.Fatalf("LoadConfig() limits = %+v", config)
	}
}

func TestLoadConfigReadsOverrides(t *testing.T) {
	t.Parallel()
	values := map[string]string{
		"AETHERFLOW_ADDRESS":                  ":9090",
		"DEEPSEEK_API_KEY":                    "secret",
		"AETHERFLOW_MAX_RUNS":                 "20",
		"AETHERFLOW_MAX_CONCURRENT_RUNS":      "4",
		"AETHERFLOW_MAX_PARALLELISM":          "3",
		"AETHERFLOW_QUEUE_CAPACITY":           "0",
		"AETHERFLOW_MAX_REQUEST_BYTES":        "512",
		"AETHERFLOW_MAX_RESPONSE_BYTES":       "1024",
		"AETHERFLOW_ALLOW_PRIVATE_HTTP":       "true",
		"AETHERFLOW_DATABASE_URL":             "postgres://aetherflow@localhost/aetherflow",
		"AETHERFLOW_DATABASE_MAX_CONNECTIONS": "4",
		"AETHERFLOW_RESUME_EXECUTION_ENABLED": "true",
	}
	config, err := LoadConfig(func(name string) (string, bool) {
		value, exists := values[name]
		return value, exists
	})
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if config.Address != ":9090" || config.DeepSeekAPIKey != "secret" || config.MaxConcurrentRuns != 4 || config.QueueCapacity != 0 || !config.AllowPrivateHTTP || config.DatabaseMaxConns != 4 || !config.ResumeExecutionEnabled {
		t.Fatalf("LoadConfig() = %+v", config)
	}
}

func TestLoadConfigReadsFileBeforeEnvironment(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "aetherflow.yaml")
	content := []byte("address: 127.0.0.1:9090\ndeepseek_api_key: file-secret\nmax_runs: 20\nmax_concurrent_runs: 4\nmax_parallelism: 3\nqueue_capacity: 0\nmax_request_bytes: 512\nmax_response_bytes: 1024\n")
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
	values := map[string]string{"AETHERFLOW_CONFIG": path, "DEEPSEEK_API_KEY": "environment-secret"}
	config, err := LoadConfig(func(name string) (string, bool) {
		value, exists := values[name]
		return value, exists
	})
	if err != nil {
		t.Fatalf("LoadConfig() error = %v", err)
	}
	if config.Address != "127.0.0.1:9090" || config.DeepSeekAPIKey != "environment-secret" || config.MaxParallelism != 3 {
		t.Fatalf("LoadConfig() = %+v", config)
	}
}

func TestLoadConfigRejectsUnsafeFilePermissions(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "aetherflow.yaml")
	if err := os.WriteFile(path, []byte("deepseek_api_key: secret\n"), 0o644); err != nil {
		t.Fatalf("write config: %v", err)
	}
	_, err := LoadConfig(func(name string) (string, bool) {
		if name == "AETHERFLOW_CONFIG" {
			return path, true
		}
		return "", false
	})
	if err == nil {
		t.Fatal("LoadConfig() error = nil")
	}
}

func TestLoadConfigRejectsInvalidLimits(t *testing.T) {
	t.Parallel()
	tests := []map[string]string{
		{"AETHERFLOW_MAX_PARALLELISM": "0"},
		{"AETHERFLOW_MAX_REQUEST_BYTES": "not-a-number"},
		{"AETHERFLOW_MAX_RUNS": "2", "AETHERFLOW_MAX_CONCURRENT_RUNS": "3"},
	}
	for _, values := range tests {
		values := values
		t.Run("invalid", func(t *testing.T) {
			t.Parallel()
			_, err := LoadConfig(func(name string) (string, bool) {
				value, exists := values[name]
				return value, exists
			})
			if err == nil {
				t.Fatal("LoadConfig() error = nil")
			}
		})
	}
}

func TestLoadConfigRejectsInvalidResumeExecutionFlag(t *testing.T) {
	_, err := LoadConfig(func(name string) (string, bool) {
		if name == "AETHERFLOW_RESUME_EXECUTION_ENABLED" {
			return "maybe", true
		}
		return "", false
	})
	if err == nil {
		t.Fatal("LoadConfig() error = nil")
	}
}
