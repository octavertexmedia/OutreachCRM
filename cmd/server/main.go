package main

import (
	"context"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/manishkumar/outreachcrm/internal/auth"
	"github.com/manishkumar/outreachcrm/internal/backup"
	"github.com/manishkumar/outreachcrm/internal/config"
	"github.com/manishkumar/outreachcrm/internal/crypto"
	"github.com/manishkumar/outreachcrm/internal/deliverability"
	"github.com/manishkumar/outreachcrm/internal/enrichment"
	"github.com/manishkumar/outreachcrm/internal/handlers"
	"github.com/manishkumar/outreachcrm/internal/imapsync"
	"github.com/manishkumar/outreachcrm/internal/inbox"
	"github.com/manishkumar/outreachcrm/internal/llm"
	"github.com/manishkumar/outreachcrm/internal/mail"
	"github.com/manishkumar/outreachcrm/internal/oauth"
	"github.com/manishkumar/outreachcrm/internal/prospects"
	"github.com/manishkumar/outreachcrm/internal/search"
	"github.com/manishkumar/outreachcrm/internal/sequencing"
	"github.com/manishkumar/outreachcrm/internal/store"
	"github.com/manishkumar/outreachcrm/internal/unsub"
	"github.com/manishkumar/outreachcrm/internal/writing"
	"github.com/manishkumar/outreachcrm/web"
)

func main() {
	slog.SetDefault(slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: slog.LevelInfo})))
	cfg := config.Load()

	st, err := store.OpenAuto(cfg.DataDir, cfg.DatabaseURL)
	if err != nil {
		slog.Error("store open", "err", err)
		os.Exit(1)
	}
	defer st.Close()
	slog.Info("store ready", "backend", st.Backend())

	if err := st.BootstrapAdmin(cfg.BootstrapAdminEmail, cfg.BootstrapAdminPassword); err != nil {
		slog.Error("bootstrap admin", "err", err)
		os.Exit(1)
	}
	if ovmID, revID, err := st.EnsureBrandWorkspaces(); err != nil {
		slog.Error("brand workspaces", "err", err)
		os.Exit(1)
	} else {
		slog.Info("workspaces ready", "default", "Default", "octavertex", ovmID, "revnext", revID)
	}
	_ = st.SetSetting("pii_retention_days", strconv.Itoa(cfg.PIIRetentionDays))

	box, err := crypto.New(cfg.EncryptionKey)
	if err != nil {
		slog.Error("crypto", "err", err)
		os.Exit(1)
	}

	llmClient := llm.New(cfg.OpenAIAPIKey, cfg.OpenAIBaseURL, cfg.OpenAIModel)
	authMgr := auth.New(cfg.SessionSecret, cfg.CookieSecure)
	oauthMgr := oauth.New(cfg.GoogleClientID, cfg.GoogleClientSecret, cfg.MicrosoftClientID, cfg.MicrosoftClientSecret, cfg.OAuthRedirectBase)
	enrichSvc := &enrichment.Service{LLM: llmClient}
	writeSvc := &writing.Service{LLM: llmClient}
	inboxSvc := &inbox.Service{LLM: llmClient}
	dc := deliverability.DefaultConfig()
	dc.SMTPVerify = cfg.SMTPVerify
	dc.BlacklistCheck = cfg.BlacklistCheck
	dc.RequireAuth = cfg.RequireSendAuth
	dc.OptimizeSendTime = cfg.OptimizeSendTime
	eng := deliverability.New(dc)

	embedder := search.ResolveEmbedder(cfg.OpenAIAPIKey, cfg.OpenAIBaseURL, cfg.OpenAIEmbedModel)
	searchSvc, err := search.Open(cfg.DataDir, st, embedder, cfg.DatabaseURL)
	if err != nil {
		slog.Error("search open", "err", err)
		os.Exit(1)
	}
	defer searchSvc.Close()

	srv, err := handlers.New(st, authMgr, box, oauthMgr, cfg, enrichSvc, writeSvc, inboxSvc, eng, searchSvc, web.FS)
	if err != nil {
		slog.Error("handlers", "err", err)
		os.Exit(1)
	}

	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer cancel()

	if !cfg.DryRunSMTP && (strings.Contains(cfg.PublicBaseURL, "localhost") || strings.Contains(cfg.PublicBaseURL, "127.0.0.1")) {
		slog.Warn("PUBLIC_BASE_URL points at localhost: unsubscribe and tracking links in campaign mail will not work for recipients", "public_base_url", cfg.PublicBaseURL)
	}
	sendWorker := &sequencing.Worker{
		Store: st, Sender: &mail.Sender{DryRun: cfg.DryRunSMTP}, Box: box, OAuth: oauthMgr,
		Auth: authMgr, Deliverability: eng, PublicBaseURL: cfg.PublicBaseURL,
		Unsub:    unsub.NewSigner(cfg.EncryptionKey),
		Interval: cfg.WorkerInterval, Batch: 10, MaxAttempts: cfg.MaxSendAttempts,
	}
	go sendWorker.Run(ctx)

	imapWorker := &imapsync.Worker{
		Store: st, Box: box, OAuth: oauthMgr, Classify: inboxSvc,
		Writing: writeSvc, AIMode: cfg.AIMode, Interval: cfg.IMAPInterval,
	}
	go imapWorker.Run(ctx)

	// Keeps the prospect-memory layer current: classify any replies behind the
	// current classifier, then recompute priorities. Webhooks give freshness;
	// this gives correctness when one is missed.
	prospectWorker := &prospects.Worker{
		Store:         st,
		Interval:      cfg.ProspectSweepInterval,
		ClassifyBatch: 2000,
	}
	go prospectWorker.Run(ctx)

	go backup.RunPeriodically(ctx.Done(), cfg.DataDir, cfg.BackupInterval)
	go func() {
		t := time.NewTicker(12 * time.Hour)
		defer t.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-t.C:
				days, _ := strconv.Atoi(st.GetSetting("pii_retention_days", strconv.Itoa(cfg.PIIRetentionDays)))
				n, err := st.PurgeOldPII(days)
				if err != nil {
					slog.Error("pii purge", "err", err)
				} else if n > 0 {
					slog.Info("pii purge", "rows", n)
				}
				if c, err := st.PruneCallLogs(days); err != nil {
					slog.Error("call log purge", "err", err)
				} else if c > 0 {
					slog.Info("call log purge", "rows", c)
				}
			}
		}
	}()

	httpSrv := &http.Server{Addr: cfg.Addr, Handler: srv.Routes(), ReadHeaderTimeout: 10 * time.Second}

	go func() {
		slog.Info("listening", "addr", cfg.Addr, "version", cfg.AppVersion, "tls", cfg.TLSCertFile != "", "dry_run_smtp", cfg.DryRunSMTP)
		var err error
		if cfg.TLSCertFile != "" && cfg.TLSKeyFile != "" {
			err = httpSrv.ListenAndServeTLS(cfg.TLSCertFile, cfg.TLSKeyFile)
		} else {
			err = httpSrv.ListenAndServe()
		}
		if err != nil && err != http.ErrServerClosed {
			slog.Error("http", "err", err)
			os.Exit(1)
		}
	}()

	<-ctx.Done()
	shutdownCtx, shutdownCancel := context.WithTimeout(context.Background(), 8*time.Second)
	defer shutdownCancel()
	_ = httpSrv.Shutdown(shutdownCtx)
	_ = backup.Snapshot(cfg.DataDir)
	slog.Info("shutdown complete")
}
