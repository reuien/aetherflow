package app

import (
	"errors"
	"fmt"
	"strconv"
)

const (
	defaultAddress          = "127.0.0.1:8080"
	defaultDeepSeekModel    = "deepseek-flash"
	defaultMaxRequestBytes  = int64(1 << 20)
	defaultMaxResponseBytes = int64(4 << 20)
)

// LookupEnv abstracts environment access so configuration parsing stays testable.
type LookupEnv func(string) (string, bool)

// Config contains process-level settings for the single-process runtime.
type Config struct {
	Address           string
	DeepSeekAPIKey    string
	DeepSeekEndpoint  string
	DeepSeekModel     string
	MaxRuns           int
	MaxConcurrentRuns int
	MaxParallelism    int
	QueueCapacity     int
	MaxRequestBytes   int64
	MaxResponseBytes  int64
}

// LoadConfig reads configuration from environment variables and applies safe local defaults.
func LoadConfig(lookup LookupEnv) (Config, error) {
	if lookup == nil {
		return Config{}, errors.New("app: environment lookup is required")
	}
	config := Config{
		Address:           valueOrDefault(lookup, "AETHERFLOW_ADDRESS", defaultAddress),
		DeepSeekAPIKey:    valueOrDefault(lookup, "DEEPSEEK_API_KEY", ""),
		DeepSeekEndpoint:  valueOrDefault(lookup, "DEEPSEEK_ENDPOINT", ""),
		DeepSeekModel:     valueOrDefault(lookup, "DEEPSEEK_MODEL", defaultDeepSeekModel),
		MaxRuns:           1_000,
		MaxConcurrentRuns: 16,
		MaxParallelism:    8,
		QueueCapacity:     8,
		MaxRequestBytes:   defaultMaxRequestBytes,
		MaxResponseBytes:  defaultMaxResponseBytes,
	}

	var err error
	if config.MaxRuns, err = intSetting(lookup, "AETHERFLOW_MAX_RUNS", config.MaxRuns, 1); err != nil {
		return Config{}, err
	}
	if config.MaxConcurrentRuns, err = intSetting(lookup, "AETHERFLOW_MAX_CONCURRENT_RUNS", config.MaxConcurrentRuns, 1); err != nil {
		return Config{}, err
	}
	if config.MaxParallelism, err = intSetting(lookup, "AETHERFLOW_MAX_PARALLELISM", config.MaxParallelism, 1); err != nil {
		return Config{}, err
	}
	if config.QueueCapacity, err = intSetting(lookup, "AETHERFLOW_QUEUE_CAPACITY", config.QueueCapacity, 0); err != nil {
		return Config{}, err
	}
	if config.MaxRequestBytes, err = int64Setting(lookup, "AETHERFLOW_MAX_REQUEST_BYTES", config.MaxRequestBytes, 1); err != nil {
		return Config{}, err
	}
	if config.MaxResponseBytes, err = int64Setting(lookup, "AETHERFLOW_MAX_RESPONSE_BYTES", config.MaxResponseBytes, 1); err != nil {
		return Config{}, err
	}
	if config.MaxConcurrentRuns > config.MaxRuns {
		return Config{}, errors.New("app: AETHERFLOW_MAX_CONCURRENT_RUNS cannot exceed AETHERFLOW_MAX_RUNS")
	}
	return config, nil
}

func valueOrDefault(lookup LookupEnv, name, fallback string) string {
	if value, exists := lookup(name); exists && value != "" {
		return value
	}
	return fallback
}

func intSetting(lookup LookupEnv, name string, fallback, minimum int) (int, error) {
	value, exists := lookup(name)
	if !exists || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.Atoi(value)
	if err != nil || parsed < minimum {
		return 0, fmt.Errorf("app: %s must be an integer greater than or equal to %d", name, minimum)
	}
	return parsed, nil
}

func int64Setting(lookup LookupEnv, name string, fallback, minimum int64) (int64, error) {
	value, exists := lookup(name)
	if !exists || value == "" {
		return fallback, nil
	}
	parsed, err := strconv.ParseInt(value, 10, 64)
	if err != nil || parsed < minimum {
		return 0, fmt.Errorf("app: %s must be an integer greater than or equal to %d", name, minimum)
	}
	return parsed, nil
}
