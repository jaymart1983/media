package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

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
		Description:  "100% Native Media platform: Streaming Explorer (TMDB), Built-in Go Usenet NNTP Engine + Newznab, Intel QSV HEVC/EAC3 Transcoder + mkvpropedit, Native Streaming, and Gemini AI Media Audit.",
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
		NotifySvc: notifySvc,
		Scheduler: sched,
		Logger:    logger,
	})
	mediaSvc.Register(mux, mcpSrv)
	mediaSvc.Start(ctx)

	if !cfg.DisableInternalJobSchedule {
		sched.Start(ctx)
	}

	handler := withMediaTrailerAndCastCSP(server.NewHandler(server.Options{
		Config:          cfg,
		Mux:             mux,
		WebFS:           web.StaticFS(),
		Logger:          logger,
		ExtraCSRFExempt: []string{"/api/tv/pair/start", "/api/app/redeem"},
	}))

	srv := &http.Server{
		Addr:              cfg.ListenAddr,
		Handler:           handler,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
	sigCtx, stop := signal.NotifyContext(ctx, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("media server listening", "slug", cfg.AppSlug, "addr", cfg.ListenAddr, "origin", cfg.PublicOrigin)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		if err != nil {
			logger.Error("server exited with error", "err", err)
			os.Exit(1)
		}
	case <-sigCtx.Done():
		shCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_ = srv.Shutdown(shCtx)
	}
}

// withMediaTrailerAndCastCSP extends the platform CSP frame-src & script-src safely for
// privacy-enhanced YouTube trailers (youtube-nocookie.com) and Google Cast SDK (gstatic.com),
// and enforces Cache-Control: no-store on /tv HTML responses so Android TV WebViews always load fresh.
func withMediaTrailerAndCastCSP(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		noStoreTV := r.URL.Path == "/tv" || strings.HasPrefix(r.URL.Path, "/tv/")
		cw := &cspHeaderWriter{ResponseWriter: w, noStoreTV: noStoreTV}
		next.ServeHTTP(cw, r)
	})
}

type cspHeaderWriter struct {
	http.ResponseWriter
	noStoreTV bool
	patched   bool
}

func (w *cspHeaderWriter) patchHeaders() {
	if w.patched {
		return
	}
	w.patched = true
	if w.noStoreTV {
		w.Header().Set("Cache-Control", "no-store")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
	}
	csp := w.Header().Get("Content-Security-Policy")
	if csp == "" {
		return
	}
	if strings.Contains(csp, "frame-src ") && !strings.Contains(csp, "youtube-nocookie.com") {
		csp = strings.Replace(csp, "frame-src ", "frame-src https://www.youtube-nocookie.com https://www.youtube.com ", 1)
	}
	if strings.Contains(csp, "script-src ") && !strings.Contains(csp, "gstatic.com") {
		csp = strings.Replace(csp, "script-src ", "script-src https://www.gstatic.com ", 1)
	}
	w.Header().Set("Content-Security-Policy", csp)
}

func (w *cspHeaderWriter) WriteHeader(code int) {
	w.patchHeaders()
	w.ResponseWriter.WriteHeader(code)
}

func (w *cspHeaderWriter) Write(b []byte) (int, error) {
	w.patchHeaders()
	return w.ResponseWriter.Write(b)
}

func (w *cspHeaderWriter) Flush() {
	w.patchHeaders()
	if f, ok := w.ResponseWriter.(http.Flusher); ok {
		f.Flush()
	}
}
