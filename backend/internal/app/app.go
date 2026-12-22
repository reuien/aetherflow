package app

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/netip"
	"time"

	"github.com/reuien/aetherflow/internal/aigateway"
	"github.com/reuien/aetherflow/internal/api"
	"github.com/reuien/aetherflow/internal/credentials"
	"github.com/reuien/aetherflow/internal/executor"
	postgresstore "github.com/reuien/aetherflow/internal/persistence/postgres"
	"github.com/reuien/aetherflow/internal/runservice"
	"github.com/reuien/aetherflow/internal/scheduler"
	"github.com/reuien/aetherflow/internal/sessionstore"
	"github.com/reuien/aetherflow/internal/workflow"
	"github.com/reuien/aetherflow/internal/workflowcatalog"
)

// Run assembles the single-process runtime and blocks until shutdown or server failure.
func Run(ctx context.Context, config Config, logger *slog.Logger) (result error) {
	if ctx == nil || logger == nil {
		return errors.New("app: context and logger are required")
	}
	if config.AllowPrivateHTTP || config.LocalGitHubTUN || config.LocalModelHTTP {
		addr, err := netip.ParseAddrPort(config.Address)
		if err != nil || !addr.Addr().IsLoopback() {
			return errors.New("local HTTP exceptions require a numeric loopback listen address")
		}
		if config.AllowPrivateHTTP && config.LocalGitHubTUN {
			return errors.New("private HTTP and local GitHub TUN cannot be enabled together")
		}
		if config.AllowPrivateHTTP {
			logger.Warn("workflow HTTP private LAN access enabled for local development")
		}
	}
	if err := executor.ValidateModelEndpoint(config.DeepSeekEndpoint, config.LocalModelHTTP); err != nil {
		return err
	}
	access, err := api.NewAccess(config.SessionWorkspace, config.APIToken, config.Address, config.LocalAccess, config.RequestsPerMinute)
	if err != nil {
		return err
	}
	if config.APIToken == "" {
		logger.Warn("local loopback access enabled")
	}
	if err := validateResumePreparationLimit(config); err != nil {
		return err
	}
	if err := validateModelQuota(config); err != nil {
		return err
	}
	ctx, stopRuntime := context.WithCancel(ctx)
	var stages []closeStage
	defer func() {
		stopRuntime()
		result = errors.Join(result, shutdown(logger, time.Duration(config.ShutdownSeconds)*time.Second, stages))
	}()
	var sessions *sessionstore.Manager
	var chatStore api.ConversationStore
	var runStore runservice.Sessions
	if config.RedisURL != "" {
		probe, stop := context.WithTimeout(ctx, 4*time.Second)
		manager, err := sessionstore.OpenWithPolicy(probe, config.RedisURL, config.SessionWorkspace, sessionstore.Policy{Mirror: config.DatabaseURL != "", RepairDir: config.RepairDir, ChatDays: config.ChatDays, RunDays: config.RunDays, IdempotencyDays: config.IdempotencyDays, OnLeaseLost: func() { logger.Error("Redis writer lease lost"); stopRuntime() }})
		stop()
		if err != nil {
			return err
		}
		stages = append(stages, closeStage{"redis", func(context.Context) error { return manager.Close() }})
		sessions, chatStore, runStore = manager, manager, manager
		logger.Info("Redis session storage enabled")
	}
	var vault *credentials.Store
	if config.CredentialKey != "" && config.DatabaseURL == "" {
		return errors.New("credentials require PostgreSQL")
	}
	var runRepository runservice.Repository
	var draftRepository workflowcatalog.Repository
	var databaseReady func(context.Context) error
	if config.DatabaseURL != "" {
		databasePool, err := postgresstore.Open(ctx, postgresstore.PoolConfig{
			URL: config.DatabaseURL, MaxConnections: config.DatabaseMaxConns,
			AcquireTimeout: time.Duration(config.DatabaseAcquireMS) * time.Millisecond,
			QueryTimeout:   time.Duration(config.DatabaseQueryMS) * time.Millisecond,
		})
		if err != nil {
			return err
		}
		stages = append(stages, closeStage{"postgres", func(context.Context) error { databasePool.Close(); return nil }})
		databaseReady = databasePool.Ping
		if err := postgresstore.Migrate(ctx, databasePool); err != nil {
			return err
		}
		bindCtx, stop := context.WithTimeout(ctx, time.Duration(config.DatabaseQueryMS)*time.Millisecond)
		err = postgresstore.BindWorkspace(bindCtx, databasePool, config.SessionWorkspace)
		stop()
		if err != nil {
			return err
		}
		if config.CredentialKey != "" {
			vault, err = credentials.New(databasePool, config.SessionWorkspace, config.CredentialKey)
			if err != nil {
				return err
			}
		}
		runRepository, err = postgresstore.NewRunRepository(databasePool)
		if err != nil {
			return err
		}
		draftRepository, err = postgresstore.NewDraftRepository(databasePool)
		if err != nil {
			return err
		}
		logger.Info("PostgreSQL storage connected", "max_connections", config.DatabaseMaxConns)
	} else {
		logger.Warn("PostgreSQL persistence disabled", "reason", "database_url is empty")
	}

	providerClient := &http.Client{Timeout: 2 * time.Minute}
	var quota *aigateway.Quota
	var quotaWait time.Duration
	if settings := config.ModelQuota; settings != nil {
		var err error
		quota, err = aigateway.NewQuota(settings.RPM, settings.TPM, nil, true)
		if err != nil {
			return err
		}
		quotaWait = time.Duration(settings.MaxWaitMS) * time.Millisecond
		providerClient.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	}
	dns, err := config.trustedDNS()
	if err != nil {
		return err
	}
	httpNodeClient := executor.NewHTTPClientWithDNS(2*time.Minute, config.AllowPrivateHTTP, dns)
	registry := executor.NewRegistry()
	if err := executor.RegisterDataNodes(registry); err != nil {
		return err
	}
	if config.LocalGitHubTUN {
		httpNodeClient = executor.NewLocalGitHubClient(2*time.Minute, dns)
		logger.Info("本地联调已启用 GitHub HTTPS Fake-IP (198.18.0.0/15) TUN 建连，保留 TLS 校验和内网拦截")
	}
	var resolver executor.CredentialResolver
	if vault != nil {
		resolver = vault
	}
	httpExecutor, err := executor.NewHTTPExecutor(executor.HTTPConfig{Credentials: resolver, Client: httpNodeClient, MaxResponseBytes: config.MaxResponseBytes})
	if err != nil {
		return err
	}
	if err := registry.Register(workflow.NodeTypeHTTP, httpExecutor); err != nil {
		return err
	}
	if config.DeepSeekAPIKey != "" || vault != nil {
		deepSeekExecutor, err := executor.NewDeepSeekExecutor(executor.DeepSeekConfig{
			Credentials:    resolver,
			AllowLocalHTTP: config.LocalModelHTTP, Client: providerClient, Endpoint: config.DeepSeekEndpoint, APIKey: config.DeepSeekAPIKey,
			DefaultModel: config.DeepSeekModel, MaxResponseBytes: config.MaxResponseBytes,
		})
		if err != nil {
			return err
		}
		aiGateway, err := aigateway.New(deepSeekExecutor.Name())
		if err != nil {
			return err
		}
		if err := aiGateway.Register(deepSeekExecutor); err != nil {
			return err
		}
		var gatewayExecutor *executor.GatewayExecutor
		if quota == nil {
			gatewayExecutor, err = executor.NewGatewayExecutor(aiGateway)
		} else {
			gatewayExecutor, err = executor.NewQuotaGatewayExecutor(aiGateway, quota, config.DeepSeekModel, config.ModelQuota.MaxOutputTokens)
		}
		if err != nil {
			return err
		}
		if err := registry.Register(workflow.NodeTypeLLM, gatewayExecutor); err != nil {
			return err
		}
	} else {
		logger.Warn("DeepSeek executor disabled", "reason", "DEEPSEEK_API_KEY is empty")
	}

	runScheduler, err := scheduler.New(registry, scheduler.Config{MaxParallelism: config.MaxParallelism, QueueCapacity: config.QueueCapacity, QuotaWait: quotaWait})
	if err != nil {
		return err
	}
	runService, err := runservice.New(ctx, runScheduler, runservice.Config{
		Sessions: runStore, MaxRecords: config.MaxRuns, MaxConcurrent: config.MaxConcurrentRuns,
		MaxEventSubscribers: config.MaxEventSubscribers, EventBuffer: config.EventBuffer,
		PersistenceTimeout: time.Duration(config.DatabaseQueryMS) * time.Millisecond,
		Logger:             logger, Repository: runRepository,
		CapabilityResolver: registry, ResumeExecutionEnabled: config.ResumeExecutionEnabled,
		MaxResumePreparations: config.MaxResumePreparations, ModelQuotaEnabled: quota != nil,
	})
	if err != nil {
		return err
	}
	stages = append(stages, closeStage{"runs", func(closeCtx context.Context) error {
		defer httpNodeClient.CloseIdleConnections()
		defer providerClient.CloseIdleConnections()
		err := runService.CloseContext(closeCtx)
		if err != nil {
			stats := runService.Stats()
			logger.Warn("workflow drain incomplete", "active_runs", stats.ActiveRuns, "executing_runs", stats.ExecutingRuns, "queued_runs", stats.QueuedRuns, "resume_preparations", stats.ResumePreparations)
		}
		return err
	}})

	catalog, err := workflowcatalog.New(draftRepository, workflowcatalog.Config{
		WorkspaceID:        config.SessionWorkspace,
		PersistenceTimeout: time.Duration(config.DatabaseQueryMS) * time.Millisecond,
	})
	if err != nil {
		return err
	}
	handler, err := api.New(runService, api.Config{Credentials: vault, Debugger: runScheduler, Sessions: chatStore, Catalog: catalog, Readiness: func(probe context.Context) error {
		if err := runService.Ready(probe); err != nil {
			return err
		}
		if sessions != nil {
			if err := sessions.Ready(probe); err != nil {
				return err
			}
		}
		if databaseReady != nil {
			return databaseReady(probe)
		}
		return nil
	}, MaxRequestBytes: config.MaxRequestBytes, Logger: logger})
	if err != nil {
		return err
	}
	server := &http.Server{
		Addr:              config.Address,
		Handler:           access.Wrap(handler),
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       15 * time.Second,
		WriteTimeout:      15 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	stages = append(stages, closeStage{"http", func(closeCtx context.Context) error {
		if err := server.Shutdown(closeCtx); err != nil {
			_ = server.Close()
			return err
		}
		return nil
	}})
	serverErrors := make(chan error, 1)
	go func() {
		logger.Info("AetherFlow API listening", "address", config.Address)
		serverErrors <- server.ListenAndServe()
	}()

	select {
	case err := <-serverErrors:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		return nil
	}
}
