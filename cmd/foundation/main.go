package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"sync"
	"syscall"
	"time"
	_ "time/tzdata"

	"github.com/great-magician-01/foundation/internal/ai"
	"github.com/great-magician-01/foundation/internal/cloud"
	"github.com/great-magician-01/foundation/internal/config"
	"github.com/great-magician-01/foundation/internal/httpapi"
	"github.com/great-magician-01/foundation/internal/logging"
	"github.com/great-magician-01/foundation/internal/model"
	"github.com/great-magician-01/foundation/internal/pipeline"
	"github.com/great-magician-01/foundation/internal/provider"
	"github.com/great-magician-01/foundation/internal/service"
	"github.com/great-magician-01/foundation/internal/store"
)

func main() {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintln(os.Stderr, "foundation:", err)
		os.Exit(1)
	}
	logger, closeLogs, err := logging.New(cfg.LogLevel, cfg.LogDir, cfg.Location)
	if err != nil {
		fmt.Fprintln(os.Stderr, "foundation:", err)
		os.Exit(1)
	}
	defer closeLogs()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	if err := run(ctx, cfg, logger); err != nil {
		logger.Error("foundation stopped with error", "error", err.Error())
		closeLogs() // os.Exit skips deferred calls; flush the queued records first
		os.Exit(1)
	}
}

func run(ctx context.Context, cfg config.Config, logger *slog.Logger) error {
	startupCtx, cancelStartup := context.WithTimeout(ctx, 30*time.Second)
	defer cancelStartup()

	if err := os.MkdirAll(cfg.UploadDir, 0o755); err != nil {
		return fmt.Errorf("create upload directory: %w", err)
	}
	st, err := store.Open(startupCtx, cfg.DSN(), cfg.DB.Schema)
	if err != nil {
		return err
	}
	defer st.Close()
	if err := st.Migrate(startupCtx); err != nil {
		return err
	}
	defaults := model.Settings{ScheduleCron: cfg.ScheduleCron, Timezone: cfg.Timezone, LookbackHours: cfg.LookbackHours, FollowPullLimit: cfg.FollowPullLimit}
	if err := st.EnsureDefaults(startupCtx, defaults, seedCategories()); err != nil {
		return err
	}
	integrationDefaults := model.IntegrationSettings{
		DeepSeekAPIKey: cfg.DeepSeekAPIKey, TavilyAPIKey: cfg.TavilyAPIKey,
		CloudBaseURL: cfg.CloudBaseURL, CloudInternalToken: cfg.CloudToken,
	}
	if err := st.EnsureIntegrationDefaults(startupCtx, integrationDefaults); err != nil {
		return err
	}
	integrationSettings, err := st.GetIntegrationSettings(startupCtx)
	if err != nil {
		return err
	}

	router := provider.NewRouter(provider.RouterOptions{
		TavilyAPIKey: integrationSettings.TavilyAPIKey, TavilyBaseURL: cfg.TavilyBaseURL,
		DeepSeekAPIKey: integrationSettings.DeepSeekAPIKey, DeepSeekBaseURL: cfg.DeepSeekBaseURL,
		Timeout: cfg.ProviderTimeout, Recorder: st, UsageSink: st, Logger: logger,
	})
	aiClient := ai.NewClient(cfg.DeepSeekBaseURL, integrationSettings.DeepSeekAPIKey, cfg.DeepSeekModel, cfg.ModelTimeout, st)
	cloudClient := cloud.NewClient(integrationSettings.CloudBaseURL, integrationSettings.CloudInternalToken, cfg.ProviderTimeout)
	integrationService := service.NewIntegrationService(st, router, aiClient, cloudClient, cfg)
	runner := pipeline.NewRunner(st, router, aiClient, cloudClient, logger, cfg.Location)
	runWorker := service.NewRunWorker(st, runner, logger, cfg.Location, cfg.RunTimeout, 5*time.Second)
	outboxWorker := service.NewOutboxWorker(st, cloudClient, logger, cfg.OutboxPollEvery, cfg.ProviderTimeout)
	scheduler := service.NewScheduler(st, runWorker, logger, cfg.Location, cfg.SchedulerPollEvery, cfg.CatchUpMaxDays)
	handler := httpapi.New(httpapi.Deps{
		Store: st, Worker: runWorker, Outbox: outboxWorker, Scheduler: scheduler,
		Router: router, AI: aiClient, Cloud: cloudClient, Integrations: integrationService, Logger: logger, Location: cfg.Location,
		AllowedHosts: cfg.AllowedHosts,
	}).Handler()
	server := &http.Server{
		Addr: ":" + cfg.AppPort, Handler: handler,
		ReadHeaderTimeout: 10 * time.Second, ReadTimeout: 20 * time.Second, WriteTimeout: 30 * time.Second, IdleTimeout: 120 * time.Second,
	}

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		runWorker.Run(runCtx)
	}()
	wg.Add(1)
	go func() {
		defer wg.Done()
		outboxWorker.Run(runCtx)
	}()
	if err := scheduler.Start(runCtx); err != nil {
		cancelRun()
		wg.Wait()
		return fmt.Errorf("start scheduler: %w", err)
	}

	errCh := make(chan error, 1)
	go func() {
		err := server.ListenAndServe()
		if errors.Is(err, http.ErrServerClosed) {
			err = nil
		}
		errCh <- err
	}()
	logger.Info("foundation started",
		"addr", server.Addr, "timezone", cfg.Timezone, "db_schema", cfg.DB.Schema,
		"deepseek_configured", aiClient.Enabled(), "deepseek_model", aiClient.Model(),
		"tavily_configured", integrationSettings.TavilyAPIKey != "", "cloud_sync_enabled", cloudClient.Enabled(),
	)

	var runErr error
	select {
	case <-ctx.Done():
		logger.Info("shutdown signal received")
	case err := <-errCh:
		runErr = err
		if err != nil {
			logger.Error("http server stopped unexpectedly", "error", err.Error())
		}
	}
	scheduler.Stop()
	cancelRun()
	shutdownCtx, cancelShutdown := context.WithTimeout(context.Background(), 15*time.Second)
	_ = server.Shutdown(shutdownCtx)
	cancelShutdown()
	wg.Wait()
	return runErr
}

func seedCategories() []model.Category {
	return []model.Category{
		{
			ID: model.SectionAI, Name: "人工智能",
			Description: "覆盖基础模型、AI 产品、开发工具、重要研究、行业与政策动态。",
			Enabled:     true, SortOrder: 1,
			FocusAreas: []string{"大语言模型", "AI Agent", "开发工具与开源项目", "AI 研究与论文", "AI 产品与行业动态"},
			MaxQueries: 5, MaxResultsPerQuery: 10, MaxItems: 12, MaxFetches: 20,
		},
		{
			ID: model.SectionACG, Name: "ACG 动态",
			Description: "关注动画、漫画、游戏作品及相关官方动态，优先官方公告和原始来源。",
			Enabled:     true, SortOrder: 2,
			FocusAreas: []string{"动画新作与官方公告", "漫画与轻小说动态", "游戏发布与版本更新", "展会与线下活动", "声优与制作阵容"},
			MaxQueries: 5, MaxResultsPerQuery: 10, MaxItems: 12, MaxFetches: 20,
		},
	}
}
