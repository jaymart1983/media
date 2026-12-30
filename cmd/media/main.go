package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"strings"

	"github.com/jaymart1983/homelab-ops/platform/pkg/aithread"
	"github.com/jaymart1983/homelab-ops/platform/pkg/auth"
	"github.com/jaymart1983/homelab-ops/platform/pkg/comms"
	"github.com/jaymart1983/homelab-ops/platform/pkg/config"
	"github.com/jaymart1983/homelab-ops/platform/pkg/db"
	"github.com/jaymart1983/homelab-ops/platform/pkg/jobs"
	"github.com/jaymart1983/homelab-ops/platform/pkg/mcp"
	"github.com/jaymart1983/homelab-ops/platform/pkg/notify"
	"github.com/jaymart1983/homelab-ops/platform/pkg/server"
	"github.com/jaymart1983/homelab-ops/platform/pkg/sse"
	"github.com/jaymart1983/media/internal/domain"
	"github.com/jaymart1983/media/web"
)

// applyStagedEnvAliases maps canonical staged media.env variable names onto platform config env vars
// when the platform-specific name is not explicitly set.
func applyStagedEnvAliases() {
	alias := func(dst string, fallbacks ...string) {
		if strings.TrimSpace(os.Getenv(dst)) != "" {
			return
		}
		for _, src := range fallbacks {
			if v := strings.TrimSpace(os.Getenv(src)); v != "" {
				_ = os.Setenv(dst, v)
				return
			}
		}
	}
	alias("APP_SLUG", "MEDIA_APP_SLUG")
	if strings.TrimSpace(os.Getenv("APP_SLUG")) == "" {
		_ = os.Setenv("APP_SLUG", "media")
	}
	if strings.TrimSpace(os.Getenv("APP_NAME")) == "" {
		_ = os.Setenv("APP_NAME", "Media")
	}
	alias("APP_PUBLIC_ORIGIN", "APP_BASE_URL", "MEDIA_APP_URL")
	alias("APP_SESSION_KEY", "SESSION_SECRET", "MEDIA_SESSION_SECRET")
	alias("MEDIA_TOKEN_ENCRYPTION_KEY", "APP_ENCRYPTION_KEY")
	alias("GOOGLE_CLIENT_ID", "HOMELAB_GOOGLE_CLIENT_ID")
	alias("GOOGLE_CLIENT_SECRET", "HOMELAB_GOOGLE_CLIENT_SECRET")
	alias("GEMINI_API_KEY", "MEDIA_GEMINI_API_KEY")
}

func main() {
	logger := slog.New(slog.NewJSONHandler(os.Stdout, nil))
	ctx := context.Background()

	applyStagedEnvAliases()

	cfg, err := config.LoadFromEnv()
	if err != nil {
		logger.Error("invalid configuration", "err", err)
		os.Exit(1)
	}

	secretBox, err := domain.NewSecretBox(os.Getenv("MEDIA_TOKEN_ENCRYPTION_KEY"), cfg.SessionKey)
	if err != nil {
		logger.Error("invalid token encryption key", "err", err)
		os.Exit(1)
	}

	var (
		authStore   auth.Store
		mcpStore    mcp.Store
		domainStore domain.Store
	)
	if cfg.DatabaseURL != "" {
		pool, err := db.Open(ctx, cfg.DatabaseURL)
		if err != nil {
			logger.Error("failed to open database", "err", err)
			os.Exit(1)
		}
		defer pool.Close()
		authStore = auth.NewPostgresStore(pool)
		mcpStore = mcp.NewPostgresStore(pool)
		domainStore = domain.NewPostgresStore(pool)
	} else {
		logger.Warn("DATABASE_URL unset; running with ephemeral in-memory stores")
		authStore = auth.NewMemoryStore()
		mcpStore = mcp.NewMemoryStore()
		domainStore = domain.NewMemoryStore()
	}

	commsSvc := comms.NewService(cfg, logger)

	authSvc := auth.NewService(cfg, authStore, nil)
	authSvc.SetEmailSender(func(ctx context.Context, to, subject, body string) error {
		_, err := commsSvc.Send(ctx, comms.OutboundMessage{
			Channel: comms.ChannelEmail,
			To:      to,
			Subject: subject,
			Body:    body,
		})
		return err
	})
	authSvc.SetSMSSender(func(ctx context.Context, to, body string) error {
		_, err := commsSvc.Send(ctx, comms.OutboundMessage{
			Channel: comms.ChannelSMS,
			To:      to,
			Body:    body,
		})
		return err
	})

	mcpSrv := mcp.NewServer(cfg, mcpStore, authSvc, authStore)
	mcpSrv.SetServerInfo(mcp.ServerInfo{
		Name:         cfg.AppSlug,
		Title:        cfg.AppName,
		Version:      "1.0.0",
		Description:  "Unified Media platform: Streaming Explorer (TMDB v3/v4 + Plex/Sonarr/Radarr), Intel QSV HEVC/EAC3 Transcoder + mkvpropedit, and Gemini AI Media Audit.",
		WebsiteURL:   cfg.PublicOrigin,
		Instructions: "Use media_* tools to discover streaming titles, inspect library status, request movies/TV, manage transcode jobs, and run or inspect AI media health audits.",
	})

	mux := http.NewServeMux()
	authSvc.RegisterRoutes(mux)
	mcpSrv.RegisterRoutes(mux)
	commsSvc.RegisterRoutes(mux, authSvc)

	broker := sse.NewBroker()
	broker.RegisterRoutes(mux, authSvc)

	var aiProvider aithread.Provider = &aithread.EchoProvider{}
	if cfg.GeminiAPIKey != "" {
		aiProvider = aithread.NewGeminiProvider(cfg.GeminiAPIKey, cfg.GeminiModel)
	}
	aiSvc := aithread.NewService(aiProvider, broker, "You are the Media library, streaming discovery, transcoding, and health audit assistant.")
	aiSvc.RegisterRoutes(mux, authSvc)

	notifySvc := notify.NewService(broker, cfg.VAPIDPublicKey)
	notifySvc.RegisterRoutes(mux, authSvc)

	sched := jobs.NewScheduler(logger)
	sched.SetCronSecret(cfg.JobCronSecret)
	sched.RegisterRoutes(mux, authSvc)

	mediaSvc := domain.NewService(domain.Options{
		Config:    cfg,
		Store:     domainStore,
		AuthSvc:   authSvc,
		SecretBox: secretBox,
		Broker:    broker,
		Scheduler: sched,
		Logger:    logger,
	})
	mediaSvc.Register(mux, mcpSrv)
	mediaSvc.Start(ctx)

	if !cfg.DisableInternalJobSchedule {
		sched.Start(ctx)
	}

	if err := server.ListenAndServe(ctx, server.Options{
		Config: cfg,
		Mux:    mux,
		WebFS:  web.StaticFS(),
		Logger: logger,
	}); err != nil {
		logger.Error("server exited with error", "err", err)
		os.Exit(1)
	}
}
