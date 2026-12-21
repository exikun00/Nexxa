package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/exikun00/Nexxa/internal/api"
	"github.com/exikun00/Nexxa/internal/config"
	"github.com/exikun00/Nexxa/internal/database"
	"github.com/exikun00/Nexxa/internal/embedfs"
	"github.com/exikun00/Nexxa/internal/repository"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/storage"
	"github.com/exikun00/Nexxa/internal/thumbnails"
)

var version = "v1.0.0"

const (
	projectAuthor  = "exikun00 <frankcedano64@gmail.com>"
	projectLicense = "MIT"
	projectRepo    = "https://github.com/exikun00/Nexxa"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	if err := run(ctx, os.Args[1:], os.Getenv, os.Stdout); err != nil {
		fmt.Fprintf(os.Stderr, "nexxa startup error: %v\n", err)
		os.Exit(1)
	}
}

func run(ctx context.Context, args []string, getenv func(string) string, stdout io.Writer) error {
	cfg, err := config.Load(args, getenv)
	if err != nil {
		if errors.Is(err, flag.ErrHelp) {
			return nil
		}
		return err
	}
	if cfg.ShowVersion {
		fmt.Fprintf(stdout, "Nexxa %s\nAuthor:  %s\nLicense: %s\nRepo:    %s\n",
			version, projectAuthor, projectLicense, projectRepo)
		return nil
	}

	logger := slog.New(slog.NewTextHandler(stdout, &slog.HandlerOptions{
		Level: cfg.SlogLevel(),
	}))
	slog.SetDefault(logger)

	if cfg.MaxNoteMB > 10 {
		logger.Warn("max-note-mb exceeds recommended upper bound of 10 MiB", "max_note_mb", cfg.MaxNoteMB)
	}
	if cfg.TrustProxy && len(cfg.TrustedProxies) == 0 {
		logger.Warn("trust-proxy is enabled without explicit trusted-proxies; defaulting to loopback and private ranges — configure --trusted-proxies explicitly in production",
			"default_trusted_proxies", api.DefaultTrustedProxyCIDRs,
		)
	}

	if err := cfg.EnsureDataDirs(); err != nil {
		return err
	}

	db, err := database.Open(ctx, cfg.DBPath())
	if err != nil {
		return err
	}
	defer func() {
		if cerr := db.Close(); cerr != nil {
			logger.Error("close database failed", "error", cerr)
		}
	}()

	if err := db.Migrate(ctx); err != nil {
		return err
	}

	jwtSecret, err := db.EnsureJWTSecret(ctx, cfg.JWTSecret)
	if err != nil {
		return err
	}

	blobStore, err := storage.NewBlobStore(cfg.BlobsDir())
	if err != nil {
		return err
	}

	tokenMgr, err := security.NewTokenManager(jwtSecret, security.DefaultAccessTokenTTL)
	if err != nil {
		return err
	}

	staticFS, err := embedfs.DistFS()
	if err != nil {
		return fmt.Errorf("load embedded frontend: %w", err)
	}

	hasher := security.DefaultPasswordHasher()
	userRepo := repository.NewUserRepository(db)
	sessionRepo := repository.NewSessionRepository(db)
	folderRepo := repository.NewFolderRepository(db)
	fileRepo := repository.NewFileRepository(db)
	trashRepo := repository.NewTrashRepository(db)
	noteRepo := repository.NewNoteRepository(db)
	searchRepo := repository.NewSearchRepository(db)
	shareRepo := repository.NewShareRepository(db)

	eventHub := service.NewEventHub()

	storageSvc := service.NewStorageService(fileRepo, blobStore, cfg.MaxStorageBytes(), cfg.MaxThumbnailBytes())
	storageSvc.SetNoteRepository(noteRepo)
	if _, err := storageSvc.CheckOnStartup(ctx, logger); err != nil {
		return fmt.Errorf("verify storage quota on startup: %w", err)
	}

	thumbMgr := thumbnails.NewManager(db, blobStore, cfg.ThumbnailsDir(), cfg.MaxThumbnailBytes(), logger)
	if err := thumbMgr.ReconcileOnStartup(ctx); err != nil {
		return fmt.Errorf("reconcile thumbnails on startup: %w", err)
	}
	thumbMgr.SetCallbacks(thumbnails.Callbacks{
		OnThumbnailReady: func(userID, fileID string, version int, updatedAt time.Time) {
			eventHub.PublishUser(userID, "thumbnail.ready", map[string]any{
				"file_id":    fileID,
				"version":    version,
				"updated_at": updatedAt,
			})
			eventHub.PublishUser(userID, "storage.updated", map[string]any{})
		},
		OnThumbnailRemoved: func(userID, _ string) {
			eventHub.PublishUser(userID, "storage.updated", map[string]any{})
		},
		OnThumbnailsCleared: func(userID string) {
			eventHub.PublishUser(userID, "thumbnail.cleared", map[string]any{})
			eventHub.PublishUser(userID, "storage.updated", map[string]any{})
		},
	})
	storageSvc.SetThumbnailStatsProvider(thumbMgr)

	authSvc := service.NewAuthService(userRepo, sessionRepo, hasher, tokenMgr)
	authSvc.SetEventHub(eventHub)
	authSvc.SetPreferenceDefaults(cfg.DefaultLocale, cfg.TrashRetentionDays)
	fileSvc := service.NewFileService(folderRepo, fileRepo, blobStore, cfg.MaxUploadBytes(), cfg.MaxTextEditBytes())
	fileSvc.SetStorageService(storageSvc)
	fileSvc.SetThumbnailScheduler(thumbMgr)
	fileSvc.SetEventHub(eventHub)
	fileSvc.SetShareRepository(shareRepo)
	trashSvc := service.NewTrashService(trashRepo, blobStore, cfg.TrashRetentionDays, cfg.MaxTextEditBytes())
	trashSvc.SetThumbnailCleaner(thumbMgr)
	trashSvc.SetUserRepository(userRepo)
	trashSvc.SetEventHub(eventHub)
	noteSvc := service.NewNoteService(noteRepo)
	noteSvc.SetMaxContentBytes(cfg.MaxNoteBytes())
	noteSvc.SetStorageService(storageSvc)
	noteSvc.SetEventHub(eventHub)
	if _, err := noteSvc.BackfillExcerpts(ctx); err != nil {
		logger.Warn("backfill note excerpts failed", "error", err)
	}
	searchSvc := service.NewSearchService(searchRepo)
	shareSvc := service.NewShareService(shareRepo, fileRepo, folderRepo, userRepo, blobStore, hasher, tokenMgr)
	shareSvc.SetEventHub(eventHub)

	created, tempPassword, err := authSvc.BootstrapAdmin(ctx)
	if err != nil {
		return fmt.Errorf("bootstrap initial admin: %w", err)
	}
	if created {
		printFirstBootBanner(stdout, service.DefaultAdminUsername, tempPassword)
	}

	thumbCtx, cancelThumb := context.WithCancel(ctx)
	thumbMgr.Start(thumbCtx, 2)
	thumbMgr.StartBackfill()
	defer func() {
		cancelThumb()
		thumbMgr.Stop()
	}()

	janitorCtx, cancelJanitor := context.WithCancel(ctx)
	janitor := service.NewJanitor(trashSvc, sessionRepo, blobStore, logger)
	janitor.SetFileRepository(fileRepo)
	janitor.SetShareRepository(shareRepo)
	janitor.Start(janitorCtx)
	defer func() {
		cancelJanitor()
		janitor.Wait()
	}()

	router := api.NewRouter(api.ServerConfig{
		Version:              version,
		TrustProxy:           cfg.TrustProxy,
		TrustedProxies:       cfg.TrustedProxies,
		ExposeOpenAPI:        cfg.ExposeOpenAPI,
		CookieSecure:         cfg.CookieSecure,
		CORSOrigins:          cfg.CORSOrigins,
		Logger:               logger,
		DB:                   db,
		StartTime:            time.Now(),
		StaticFS:             staticFS,
		AuthService:          authSvc,
		FileService:          fileSvc,
		TrashService:         trashSvc,
		NoteService:          noteSvc,
		SearchService:        searchSvc,
		ShareService:         shareSvc,
		StorageService:       storageSvc,
		ThumbnailManager:     thumbMgr,
		EventHub:             eventHub,
		TokenManager:         tokenMgr,
		LoginLimiter:         security.NewRateLimiter(5, time.Minute),
		RefreshLimiter:       security.NewRateLimiter(30, time.Minute),
		CredentialsLimiter:   security.NewRateLimiter(10, time.Minute),
		ShareInspectLimiter:  security.NewRateLimiter(60, time.Minute),
		ShareDownloadLimiter: security.NewRateLimiter(20, time.Minute),
		ShareUnlockIPLimiter: security.NewRateLimiter(20, time.Minute),
		ShareUnlockLimiter:   security.NewRateLimiter(5, time.Minute),
		DownloadTicketStore:  security.NewDownloadTicketStore(security.DefaultDownloadTicketTTL, security.DefaultDownloadTicketMaxEntries),
	})

	srv := &http.Server{
		Addr:              cfg.Addr(),
		Handler:           router,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}

	errCh := make(chan error, 1)
	go func() {
		logger.Info("nexxa server starting",
			"version", version,
			"addr", cfg.Addr(),
			"data_dir", cfg.DataDir,
		)
		if err := srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			errCh <- err
		}
		close(errCh)
	}()

	select {
	case err := <-errCh:
		return err
	case <-ctx.Done():
		logger.Info("shutdown signal received, draining connections")
		eventHub.Close()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("graceful shutdown: %w", err)
		}
		cancelThumb()
		thumbMgr.Stop()
		cancelJanitor()
		janitor.Wait()
		logger.Info("nexxa server stopped cleanly")
		return nil
	}
}

func printFirstBootBanner(w io.Writer, username, tempPassword string) {
	fmt.Fprintf(w, "\n"+
		"============================================================\n"+
		"  NEXXA — Primer inicio detectado (usuario inicial creado)\n"+
		"============================================================\n"+
		"  Usuario:              %s\n"+
		"  Contraseña temporal:  %s\n"+
		"------------------------------------------------------------\n"+
		"  Guarda esta contraseña: solo se muestra esta única vez.\n"+
		"  Al iniciar sesión deberás cambiar usuario y contraseña.\n"+
		"============================================================\n\n",
		username,
		tempPassword,
	)
}
