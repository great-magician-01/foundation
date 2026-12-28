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
		Timeout: cfg.ProviderTimeout, Recorder: st, UsageSink: st, Logger: logger, Location: cfg.Location,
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
			Description: "覆盖基础与多模态模型、AI Agent、开发工具与开源项目、研究论文、算力与机器人、产品商业化及政策安全动态。",
			Enabled:     true, SortOrder: 1,
			FocusAreas:       []string{"大语言模型与多模态模型", "AI Agent 与工具调用", "AI 开发框架与开源项目", "AI 研究论文与基准", "AI 算力芯片与基础设施", "具身智能与机器人", "AI 应用与商业化", "AI 政策法规与安全"},
			Languages:        []string{"zh", "en"},
			SearchTopic:      "mixed",
			PreferredDomains: []string{"openai.com", "anthropic.com", "deepmind.google", "blog.google", "ai.meta.com", "mistral.ai", "huggingface.co", "arxiv.org", "github.com", "deepseek.com"},
			MaxQueries:       10, MaxResultsPerQuery: 15, MaxItems: 12, MaxFetches: 30,
		},
		{
			ID: model.SectionACG, Name: "ACG 动态",
			Description: "覆盖动画与剧场版、漫画轻小说、主机/PC 与手游动态、展会活动、声优音乐、周边模型及厂商运营变动，优先日文与官方一手来源。",
			Enabled:     true, SortOrder: 2,
			FocusAreas:       []string{"动画新作与剧场版官宣", "漫画与轻小说发售连载", "主机与PC游戏发布更新", "手游与二游版本运营", "游戏展会与线下活动", "声优制作阵容与音乐", "周边手办与模型", "厂商商业动态与停服延期"},
			Languages:        []string{"ja", "zh", "en"},
			SearchTopic:      "mixed",
			PreferredDomains: []string{"natalie.mu", "animatetimes.com", "dengekionline.com", "famitsu.com", "4gamer.net", "nintendo.com", "playstation.com", "steampowered.com"},
			MaxQueries:       10, MaxResultsPerQuery: 15, MaxItems: 12, MaxFetches: 30,
		},
	}
}
