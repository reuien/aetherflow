package app

import (
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/reuien/aetherflow/internal/executor"
	"gopkg.in/yaml.v3"
)

const (
	defaultAddress          = "127.0.0.1:8080"
	defaultDeepSeekModel    = "deepseek-flash"
	defaultMaxRequestBytes  = int64(1 << 20)
	defaultMaxResponseBytes = int64(4 << 20)
	DefaultConfigPath       = "config/aetherflow.local.yaml"
)

// LookupEnv abstracts environment access so configuration parsing stays testable.
type LookupEnv func(string) (string, bool)

// Config contains process-level settings for the single-process runtime.
type Config struct {
	CredentialKey          string            `yaml:"-" json:"-"`
	APIToken               string            `yaml:"api_token"`
	LocalAccess            bool              `yaml:"local_access"`
	LocalModelHTTP         bool              `yaml:"local_model_http"`
	RequestsPerMinute      int               `yaml:"requests_per_minute"`
	ShutdownSeconds        int               `yaml:"shutdown_seconds"`
	RepairDir              string            `yaml:"repair_dir"`
	ChatDays               int               `yaml:"chat_days"`
	RunDays                int               `yaml:"run_days"`
	IdempotencyDays        int               `yaml:"idempotency_days"`
	RedisURL               string            `yaml:"redis_url"`
	SessionWorkspace       string            `yaml:"session_workspace"`
	LocalGitHubTUN         bool              `yaml:"-"`
	TrustedDNSServer       string            `yaml:"trusted_dns_server"`
	TrustedDNSDomains      []string          `yaml:"trusted_dns_domains"`
	TrustedDNSTimeoutMS    int               `yaml:"trusted_dns_timeout_ms"`
	ModelQuota             *ModelQuotaConfig `yaml:"model_quota"`
	Address                string            `yaml:"address"`
	DeepSeekAPIKey         string            `yaml:"deepseek_api_key"`
	DeepSeekEndpoint       string            `yaml:"deepseek_endpoint"`
	DeepSeekModel          string            `yaml:"deepseek_model"`
	MaxEventSubscribers    int               `yaml:"max_event_subscribers"`
	EventBuffer            int               `yaml:"event_buffer"`
	MaxRuns                int               `yaml:"max_runs"`
	MaxConcurrentRuns      int               `yaml:"max_concurrent_runs"`
	MaxParallelism         int               `yaml:"max_parallelism"`
	QueueCapacity          int               `yaml:"queue_capacity"`
	MaxRequestBytes        int64             `yaml:"max_request_bytes"`
	MaxResponseBytes       int64             `yaml:"max_response_bytes"`
	AllowPrivateHTTP       bool              `yaml:"allow_private_http"`
	MaxResumePreparations  int               `yaml:"max_resume_preparations"`
	ResumeExecutionEnabled bool              `yaml:"resume_execution_enabled"`
	DatabaseURL            string            `yaml:"database_url"`
	DatabaseMaxConns       int32             `yaml:"database_max_connections"`
	DatabaseAcquireMS      int64             `yaml:"database_acquire_timeout_ms"`
	DatabaseQueryMS        int64             `yaml:"database_query_timeout_ms"`
}

// ModelQuotaConfig enables admission for the configured DeepSeek model.
type ModelQuotaConfig struct {
	RPM             int   `yaml:"rpm"`
	TPM             int64 `yaml:"tpm"`
	MaxOutputTokens int64 `yaml:"max_output_tokens"`
	MaxWaitMS       int64 `yaml:"max_wait_ms"`
}

// LoadConfig applies defaults, an optional local YAML file, and environment overrides in that order.
func LoadConfig(lookup LookupEnv) (Config, error) {
	if lookup == nil {
		return Config{}, errors.New("app: environment lookup is required")
	}
	config := Config{RequestsPerMinute: 600, ShutdownSeconds: 20, ChatDays: 90, RunDays: 30, IdempotencyDays: 7,
		TrustedDNSTimeoutMS: 3000,
		Address:             defaultAddress,
		DeepSeekModel:       defaultDeepSeekModel,
		MaxRuns:             1_000,
		MaxEventSubscribers: 128, EventBuffer: 64,
		MaxConcurrentRuns: 16,
		MaxParallelism:    8,
		QueueCapacity:     8,
		MaxRequestBytes:   defaultMaxRequestBytes,
		MaxResponseBytes:  defaultMaxResponseBytes,
		DatabaseMaxConns:  8,
		DatabaseAcquireMS: 5_000,
		DatabaseQueryMS:   10_000,
	}
	configPath, explicitPath := lookup("AETHERFLOW_CONFIG")
	if configPath == "" {
		configPath = DefaultConfigPath
		explicitPath = false
	}
	localFile := false
	if err := overlayConfigFile(configPath, &config); err != nil {
		if !errors.Is(err, os.ErrNotExist) || explicitPath {
			return Config{}, err
		}
	} else {
		localFile = !explicitPath
	}

	config.Address = valueOrDefault(lookup, "AETHERFLOW_ADDRESS", config.Address)
	// Existing hot reloaders may predate the Makefile environment flag.
	local := localFile && config.Address == "127.0.0.1:18088"
	if raw, ok := lookup("AETHERFLOW_LOCAL_GITHUB_TUN"); ok {
		enabled, err := strconv.ParseBool(raw)
		if err != nil {
			return Config{}, errors.New("AETHERFLOW_LOCAL_GITHUB_TUN must be true or false")
		}
		local = enabled
	}
	addr, errAddr := netip.ParseAddrPort(config.Address)
	config.LocalGitHubTUN = local && errAddr == nil && addr.Addr().IsLoopback()
	config.CredentialKey, _ = lookup("AETHERFLOW_CREDENTIAL_KEY")
	config.DeepSeekAPIKey = valueOrDefault(lookup, "DEEPSEEK_API_KEY", config.DeepSeekAPIKey)
	config.DeepSeekEndpoint = valueOrDefault(lookup, "DEEPSEEK_ENDPOINT", config.DeepSeekEndpoint)
	config.DeepSeekModel = valueOrDefault(lookup, "DEEPSEEK_MODEL", config.DeepSeekModel)
	config.RedisURL = valueOrDefault(lookup, "AETHERFLOW_REDIS_URL", config.RedisURL)
	config.SessionWorkspace = valueOrDefault(lookup, "AETHERFLOW_SESSION_WORKSPACE", config.SessionWorkspace)
	if config.SessionWorkspace == "" {
		config.SessionWorkspace = "default"
	}
	config.DatabaseURL = valueOrDefault(lookup, "AETHERFLOW_DATABASE_URL", config.DatabaseURL)
	if value, exists := lookup("AETHERFLOW_RESUME_EXECUTION_ENABLED"); exists && value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, errors.New("app: AETHERFLOW_RESUME_EXECUTION_ENABLED must be true or false")
		}
		config.ResumeExecutionEnabled = parsed
	}
	if value, exists := lookup("AETHERFLOW_ALLOW_PRIVATE_HTTP"); exists && value != "" {
		parsed, err := strconv.ParseBool(value)
		if err != nil {
			return Config{}, errors.New("app: AETHERFLOW_ALLOW_PRIVATE_HTTP must be true or false")
		}
		config.AllowPrivateHTTP = parsed
	}

	var err error
	if server, ok := lookup("AETHERFLOW_TRUSTED_DNS_SERVER"); ok {
		config.TrustedDNSServer = strings.TrimSpace(server)
	}
	if domains, ok := lookup("AETHERFLOW_TRUSTED_DNS_DOMAINS"); ok {
		config.TrustedDNSDomains = strings.Split(domains, ",")
	}
	config.TrustedDNSTimeoutMS, err = intSetting(lookup, "AETHERFLOW_TRUSTED_DNS_TIMEOUT_MS", config.TrustedDNSTimeoutMS, 1)
	if err != nil {
		return Config{}, err
	}
	if config.TrustedDNSTimeoutMS < 1 {
		return Config{}, errors.New("trusted_dns_timeout_ms must be positive")
	}
	if _, err = config.trustedDNS(); err != nil {
		return Config{}, err
	}
	if config.MaxResumePreparations, err = intSetting(lookup, "AETHERFLOW_MAX_RESUME_PREPARATIONS", config.MaxResumePreparations, 0); err != nil {
		return Config{}, err
	}
	if config.MaxEventSubscribers, err = intSetting(lookup, "AETHERFLOW_MAX_EVENT_SUBSCRIBERS", config.MaxEventSubscribers, 1); err != nil {
		return Config{}, err
	}
	if config.EventBuffer, err = intSetting(lookup, "AETHERFLOW_EVENT_BUFFER", config.EventBuffer, 1); err != nil {
		return Config{}, err
	}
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
	if databaseMaxConns, settingErr := intSetting(lookup, "AETHERFLOW_DATABASE_MAX_CONNECTIONS", int(config.DatabaseMaxConns), 1); settingErr != nil {
		return Config{}, settingErr
	} else {
		config.DatabaseMaxConns = int32(databaseMaxConns)
	}
	if config.DatabaseAcquireMS, err = int64Setting(lookup, "AETHERFLOW_DATABASE_ACQUIRE_TIMEOUT_MS", config.DatabaseAcquireMS, 1); err != nil {
		return Config{}, err
	}
	if config.DatabaseQueryMS, err = int64Setting(lookup, "AETHERFLOW_DATABASE_QUERY_TIMEOUT_MS", config.DatabaseQueryMS, 1); err != nil {
		return Config{}, err
	}
	config.APIToken = valueOrDefault(lookup, "AETHERFLOW_API_TOKEN", config.APIToken)
	config.RepairDir = valueOrDefault(lookup, "AETHERFLOW_REPAIR_DIR", config.RepairDir)
	for _, v := range []struct {
		name string
		out  *bool
	}{{"LOCAL_ACCESS", &config.LocalAccess}, {"LOCAL_MODEL_HTTP", &config.LocalModelHTTP}} {
		if raw, ok := lookup("AETHERFLOW_" + v.name); ok {
			*v.out, err = strconv.ParseBool(raw)
			if err != nil {
				return Config{}, fmt.Errorf("invalid AETHERFLOW_%s", v.name)
			}
		}
	}
	for _, v := range []struct {
		name   string
		out    *int
		lo, hi int
	}{{"REQUESTS_PER_MINUTE", &config.RequestsPerMinute, 0, 1000000}, {"SHUTDOWN_SECONDS", &config.ShutdownSeconds, 1, 300}, {"CHAT_DAYS", &config.ChatDays, 1, 3650}, {"RUN_DAYS", &config.RunDays, 1, 3650}, {"IDEMPOTENCY_DAYS", &config.IdempotencyDays, 1, 3650}} {
		*v.out, err = intSetting(lookup, "AETHERFLOW_"+v.name, *v.out, v.lo)
		if err != nil || *v.out < v.lo || *v.out > v.hi {
			return Config{}, fmt.Errorf("invalid AETHERFLOW_%s", v.name)
		}
	}
	if config.IdempotencyDays > config.RunDays {
		return Config{}, errors.New("idempotency retention exceeds run retention")
	}
	if err := validateConfig(config); err != nil {
		return Config{}, err
	}
	return config, nil
}

func overlayConfigFile(path string, config *Config) error {
	file, err := os.Open(path)
	if err != nil {
		return fmt.Errorf("app: open configuration file %q: %w", path, err)
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return fmt.Errorf("app: inspect configuration file %q: %w", path, err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return fmt.Errorf("app: configuration file %q must not be accessible by group or other users", path)
	}
	decoder := yaml.NewDecoder(file)
	decoder.KnownFields(true)
	if err := decoder.Decode(config); err != nil {
		return fmt.Errorf("app: decode configuration file %q: %w", path, err)
	}
	if err := decoder.Decode(&struct{}{}); !errors.Is(err, io.EOF) {
		if err == nil {
			return fmt.Errorf("app: configuration file %q contains multiple YAML documents", path)
		}
		return fmt.Errorf("app: decode configuration file %q: %w", path, err)
	}
	return nil
}

func validateConfig(config Config) error {
	if config.Address == "" || config.DeepSeekModel == "" {
		return errors.New("app: address and DeepSeek model are required")
	}
	if config.MaxEventSubscribers < 0 || config.EventBuffer < 0 || config.MaxRuns <= 0 || config.MaxConcurrentRuns <= 0 || config.MaxParallelism <= 0 || config.QueueCapacity < 0 || config.MaxRequestBytes <= 0 || config.MaxResponseBytes <= 0 || config.DatabaseMaxConns <= 0 || config.DatabaseAcquireMS <= 0 || config.DatabaseQueryMS <= 0 {
		return errors.New("app: configuration limits must be positive; queue capacity may be zero")
	}
	if config.MaxConcurrentRuns > config.MaxRuns {
		return errors.New("app: maximum concurrent runs cannot exceed maximum runs")
	}
	if err := validateResumePreparationLimit(config); err != nil {
		return err
	}
	return validateModelQuota(config)
}

func validateResumePreparationLimit(config Config) error {
	limit := config.MaxResumePreparations
	if limit < 0 || (limit > 0 && (config.DatabaseURL == "" || limit >= int(config.DatabaseMaxConns))) {
		return errors.New("app: max_resume_preparations must be zero or smaller than the configured PostgreSQL connection limit")
	}
	return nil
}

func validateModelQuota(config Config) error {
	quota := config.ModelQuota
	if quota == nil {
		return nil
	}
	if config.ResumeExecutionEnabled && config.DatabaseURL == "" {
		return errors.New("app: model quota with safe resume execution requires PostgreSQL")
	}
	if (config.DeepSeekAPIKey == "" && config.CredentialKey == "") || config.DeepSeekModel == "" {
		return errors.New("app: model quota requires a configured DeepSeek provider and model")
	}
	if quota.RPM <= 0 || quota.RPM > 100000 || quota.TPM <= 0 ||
		quota.MaxOutputTokens <= 0 || quota.MaxOutputTokens >= quota.TPM ||
		quota.MaxWaitMS <= 0 || quota.MaxWaitMS > 86400000 {
		return errors.New("app: invalid model_quota limits")
	}
	return nil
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

func (c Config) trustedDNS() (*executor.TrustedDNS, error) {
	if c.TrustedDNSTimeoutMS < 0 || c.TrustedDNSTimeoutMS > 30000 || c.TrustedDNSTimeoutMS == 0 && c.TrustedDNSServer != "" {
		return nil, errors.New("trusted_dns_timeout_ms must be 1..30000")
	}
	return executor.NewTrustedDNS(c.TrustedDNSServer, time.Duration(c.TrustedDNSTimeoutMS)*time.Millisecond, c.TrustedDNSDomains)
}
