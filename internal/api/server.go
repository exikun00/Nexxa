package api

import (
	"context"
	"io/fs"
	"log/slog"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"

	"github.com/exikun00/Nexxa/docs"
	"github.com/exikun00/Nexxa/internal/domain"
	"github.com/exikun00/Nexxa/internal/security"
	"github.com/exikun00/Nexxa/internal/service"
	"github.com/exikun00/Nexxa/internal/thumbnails"
)

// HealthChecker verifies database reachability for health probes.
type HealthChecker interface {
	PingContext(ctx context.Context) error
}

// ServerConfig configures the HTTP router, baseline middlewares, and service dependencies.
type ServerConfig struct {
	Version            string
	TrustProxy              bool
	TrustedProxies          []string
	ExposeOpenAPI           bool
	CookieSecure            string
	CORSOrigins             []string
	Logger                  *slog.Logger
	DB                      HealthChecker
	StartTime               time.Time
	StaticFS                fs.FS
	AuthService             *service.AuthService
	FileService             *service.FileService
	TrashService            *service.TrashService
	NoteService             *service.NoteService
	SearchService           *service.SearchService
	ShareService            *service.ShareService
	StorageService          *service.StorageService
	ThumbnailManager        *thumbnails.Manager
	EventHub                *service.EventHub
	TokenManager            *security.TokenManager
	LoginLimiter            *security.RateLimiter
	RefreshLimiter          *security.RateLimiter
	CredentialsLimiter      *security.RateLimiter
	ShareInspectLimiter     *security.RateLimiter
	ShareDownloadLimiter    *security.RateLimiter
	ShareUnlockIPLimiter    *security.RateLimiter
	ShareUnlockLimiter      *security.RateLimiter
	MaxConcurrentPublicZIPs int
	SSEPingInterval         time.Duration
	DownloadTicketStore     *security.DownloadTicketStore
}

// HealthResponse is the payload returned by GET /api/v1/health.
type HealthResponse struct {
	Status         string `json:"status"`
	Version        string `json:"version"`
	UptimeSeconds  int64  `json:"uptime_seconds"`
	MaxUploadBytes int64  `json:"max_upload_bytes,omitempty"`
}

// NewRouter builds the Chi HTTP router with baseline middlewares, /api/v1 routes,
// and optional embedded SPA static asset serving.
func NewRouter(cfg ServerConfig) chi.Router {
	if cfg.Version == "" {
		cfg.Version = "v1.0.1"
	}
	if cfg.StartTime.IsZero() {
		cfg.StartTime = time.Now()
	}
	if cfg.Logger == nil {
		cfg.Logger = slog.Default()
	}
	if cfg.CookieSecure == "" {
		cfg.CookieSecure = "auto"
	}
	if cfg.EventHub == nil && cfg.AuthService != nil {
		cfg.EventHub = cfg.AuthService.EventHub()
	}

	var spa http.Handler
	if cfg.StaticFS != nil {
		spa = SPAHandler(cfg.StaticFS)
	}

	ipResolver, err := NewClientIPResolver(cfg.TrustProxy, cfg.TrustedProxies)
	if err != nil {
		cfg.Logger.Error("invalid trusted proxy configuration; disabling proxy header trust", "error", err)
		ipResolver = &ClientIPResolver{}
	}

	r := chi.NewRouter()
	r.Use(middleware.RequestID)
	r.Use(ClientIPMiddleware(ipResolver))
	r.Use(RequestLogger(cfg.Logger))
	r.Use(JSONRecoverer(cfg.Logger))
	r.Use(RequestReadDeadline(defaultJSONReadDeadline))
	r.Use(SecurityHeaders)
	if len(cfg.CORSOrigins) > 0 {
		r.Use(CORS(cfg.CORSOrigins))
	}

	r.NotFound(func(w http.ResponseWriter, r *http.Request) {
		if spa != nil {
			spa.ServeHTTP(w, r)
			return
		}
		WriteError(w, domain.NewError(
			http.StatusNotFound,
			domain.ErrCodeNotFound,
			"Recurso no encontrado.",
		))
	})

	r.MethodNotAllowed(func(w http.ResponseWriter, _ *http.Request) {
		WriteError(w, domain.NewError(
			http.StatusMethodNotAllowed,
			domain.ErrCodeValidation,
			"Método HTTP no permitido para esta ruta.",
		))
	})

	r.Route("/api/v1", func(r chi.Router) {
		r.Get("/health", handleHealth(cfg))
		if cfg.ExposeOpenAPI {
			r.Get("/openapi.yaml", handleOpenAPISpec)
		} else if cfg.TokenManager != nil {
			r.With(RequireAuth(cfg.TokenManager, cfg.AuthService)).Get("/openapi.yaml", handleOpenAPISpec)
		} else {
			r.Get("/openapi.yaml", func(w http.ResponseWriter, _ *http.Request) {
				WriteError(w, domain.NewError(http.StatusUnauthorized, domain.ErrCodeUnauthorized, "Token de autenticación requerido."))
			})
		}

		// Public share endpoints (no user auth required)
		if cfg.ShareService != nil {
			inspectLimiter := cfg.ShareInspectLimiter
			if inspectLimiter == nil {
				inspectLimiter = security.NewRateLimiter(60, time.Minute)
			}
			downloadLimiter := cfg.ShareDownloadLimiter
			if downloadLimiter == nil {
				downloadLimiter = security.NewRateLimiter(20, time.Minute)
			}
			unlockIPLimiter := cfg.ShareUnlockIPLimiter
			if unlockIPLimiter == nil {
				unlockIPLimiter = security.NewRateLimiter(20, time.Minute)
			}
			unlockLimiter := cfg.ShareUnlockLimiter
			if unlockLimiter == nil {
				unlockLimiter = security.NewRateLimiter(5, time.Minute)
			}
			maxPublicZIPs := cfg.MaxConcurrentPublicZIPs
			if maxPublicZIPs <= 0 {
				maxPublicZIPs = defaultMaxConcurrentPublicZIPs
			}
			sh := &shareHandler{
				shares:          cfg.ShareService,
				hub:             cfg.EventHub,
				cookieSecure:    cfg.CookieSecure,
				trustProxy:      cfg.TrustProxy,
				logger:          cfg.Logger,
				zipSem:          make(chan struct{}, maxPublicZIPs),
				ssePingInterval: cfg.SSEPingInterval,
			}
			r.With(RateLimitMiddleware(inspectLimiter, func(r *http.Request) string {
				return "share_inspect:" + rateLimitIPKey(clientIP(r))
			})).Get("/public/shares/{token}", sh.handleInspectPublicShare)
			r.Get("/public/shares/{token}/events", sh.handlePublicShareEvents)
			r.With(
				RateLimitMiddleware(unlockIPLimiter, func(r *http.Request) string {
					return "share_unlock_ip:" + rateLimitIPKey(clientIP(r))
				}),
				RateLimitMiddleware(unlockLimiter, func(r *http.Request) string {
					return "share_unlock:" + rateLimitIPKey(clientIP(r)) + ":" + chi.URLParam(r, "token")
				}),
			).Post("/public/shares/{token}/unlock", sh.handleUnlockPublicShare)
			r.With(RateLimitMiddleware(downloadLimiter, func(r *http.Request) string {
				return "share_download:" + rateLimitIPKey(clientIP(r))
			})).Get("/public/shares/{token}/download", sh.handleDownloadPublicShare)
		}

		if cfg.AuthService != nil && cfg.TokenManager != nil {
			loginLimiter := cfg.LoginLimiter
			if loginLimiter == nil {
				loginLimiter = security.NewRateLimiter(5, time.Minute)
			}
			refreshLimiter := cfg.RefreshLimiter
			if refreshLimiter == nil {
				refreshLimiter = security.NewRateLimiter(30, time.Minute)
			}

			ah := &authHandler{
				auth:            cfg.AuthService,
				tokens:          cfg.TokenManager,
				cookieSecure:    cfg.CookieSecure,
				trustProxy:      cfg.TrustProxy,
				ssePingInterval: cfg.SSEPingInterval,
			}

			// Public auth endpoints
			r.With(RateLimitMiddleware(loginLimiter, func(r *http.Request) string {
				return "login:" + rateLimitIPKey(clientIP(r))
			})).Post("/auth/login", ah.handleLogin)
			r.With(RateLimitMiddleware(refreshLimiter, func(r *http.Request) string {
				return "refresh:" + rateLimitIPKey(clientIP(r))
			})).Post("/auth/refresh", ah.handleRefresh)

			credentialsLimiter := cfg.CredentialsLimiter
			if credentialsLimiter == nil {
				credentialsLimiter = security.NewRateLimiter(10, time.Minute)
			}

			// Authenticated endpoints allowed even when must_change_password == true
			r.Group(func(r chi.Router) {
				r.Use(RequireAuth(cfg.TokenManager, cfg.AuthService))
				r.Post("/auth/logout", ah.handleLogout)
				r.Get("/auth/me", ah.handleMe)
				r.Get("/auth/session-events", ah.handleSessionEvents)
				r.Get("/events", ah.handleEvents)
				r.With(RateLimitMiddleware(credentialsLimiter, func(r *http.Request) string {
					if ac, ok := AuthFromContext(r.Context()); ok {
						return "credentials:" + ac.UserID + ":" + rateLimitIPKey(clientIP(r))
					}
					return "credentials:" + rateLimitIPKey(clientIP(r))
				})).Put("/account/credentials", ah.handleUpdateCredentials)
			})

			var fh *filesHandler
			if cfg.FileService != nil && cfg.TrashService != nil {
				ticketStore := cfg.DownloadTicketStore
				if ticketStore == nil {
					ticketStore = security.NewDownloadTicketStore(
						security.DefaultDownloadTicketTTL,
						security.DefaultDownloadTicketMaxEntries,
					)
				}
				fh = &filesHandler{
					files:   cfg.FileService,
					trash:   cfg.TrashService,
					thumbs:  cfg.ThumbnailManager,
					auth:    cfg.AuthService,
					tokens:  cfg.TokenManager,
					tickets: ticketStore,
				}
				// Streaming download and preview endpoints support both Authorization: Bearer <jwt>
				// and short-lived (60s) scoped ?ticket=... query params for GET and HEAD.
				r.With(fh.requireScopedTicketAuth(security.TicketScopeDownload)).Get("/files/{id}/download", fh.handleDownloadFile)
				r.With(fh.requireScopedTicketAuth(security.TicketScopeDownload)).Head("/files/{id}/download", fh.handleDownloadFile)
				r.With(fh.requireScopedTicketAuth(security.TicketScopePreview)).Get("/files/{id}/preview", fh.handlePreviewFile)
				r.With(fh.requireScopedTicketAuth(security.TicketScopePreview)).Head("/files/{id}/preview", fh.handlePreviewFile)
				r.With(fh.requireScopedTicketAuth(security.TicketScopeTrashPreview)).Get("/trash/files/{id}/preview", fh.handlePreviewTrashedFile)
				r.With(fh.requireScopedTicketAuth(security.TicketScopeTrashPreview)).Head("/trash/files/{id}/preview", fh.handlePreviewTrashedFile)
			}

			// Authenticated endpoints requiring initial password change to be completed
			r.Group(func(r chi.Router) {
				r.Use(RequireAuth(cfg.TokenManager, cfg.AuthService))
				r.Use(RequirePasswordChanged)

				r.Patch("/account/preferences", ah.handleUpdatePreferences)
				r.Get("/account/sessions", ah.handleListSessions)
				r.Delete("/account/sessions", ah.handleRevokeOtherSessions)
				r.Delete("/account/sessions/{id}", ah.handleRevokeSession)

				if fh != nil {
					// Folders
					r.Get("/folders", fh.handleListFolderContents)
					r.Get("/folders/tree", fh.handleListFolderTree)
					r.Post("/folders", fh.handleCreateFolder)
					r.Get("/folders/{id}", fh.handleGetFolder)
					r.Patch("/folders/{id}", fh.handleUpdateFolder)
					r.Post("/folders/{id}/copy", fh.handleCopyFolder)
					r.Delete("/folders/{id}", fh.handleDeleteFolder)

					// Files
					r.Get("/files", fh.handleListFiles)
					r.Post("/files/upload", fh.handleUploadFile)
					r.Post("/files/text", fh.handleCreateTextFile)
					r.Get("/files/{id}", fh.handleGetFile)
					r.Patch("/files/{id}", fh.handleUpdateFile)
					r.Post("/files/{id}/copy", fh.handleCopyFile)
					r.Get("/files/{id}/content", fh.handleGetFileContent)
					r.Put("/files/{id}/content", fh.handleUpdateFileContent)
					r.Post("/files/{id}/download-ticket", fh.handleCreateDownloadTicket)
					r.Post("/files/{id}/preview-ticket", fh.handleCreatePreviewTicket)
					r.Get("/files/{id}/thumbnail", fh.handleGetFileThumbnail)
					r.Get("/files/{id}/zip-entries", fh.handleListZipEntries)
					r.Delete("/files/{id}", fh.handleDeleteFile)

					// Trash
					r.Get("/trash", fh.handleListTrash)
					r.Post("/trash/restore", fh.handleRestoreTrash)
					r.Post("/trash/restore-all", fh.handleRestoreAllTrash)
					r.Post("/trash/files/{id}/preview-ticket", fh.handleCreateTrashedPreviewTicket)
					r.Get("/trash/files/{id}/content", fh.handleGetTrashedFileContent)
					r.Get("/trash/files/{id}/zip-entries", fh.handleListTrashedZipEntries)
					r.Delete("/trash/{type}/{id}", fh.handlePurgeTrashItem)
					r.Delete("/trash", fh.handleEmptyTrash)
				}

				if cfg.NoteService != nil || cfg.SearchService != nil {
					nsh := &notesSearchHandler{
						notes:  cfg.NoteService,
						search: cfg.SearchService,
					}
					if cfg.NoteService != nil {
						r.Get("/notes", nsh.handleListNotes)
						r.Get("/notes/tags", nsh.handleListNoteTags)
						r.Post("/notes", nsh.handleCreateNote)
						r.Get("/notes/{id}", nsh.handleGetNote)
						r.Patch("/notes/{id}", nsh.handleUpdateNote)
						r.Delete("/notes/{id}", nsh.handleDeleteNote)
					}
					if cfg.SearchService != nil {
						r.Get("/search", nsh.handleSearch)
					}
				}

				if cfg.ShareService != nil {
					sh := &shareHandler{
						shares:       cfg.ShareService,
						hub:          cfg.EventHub,
						cookieSecure: cfg.CookieSecure,
						trustProxy:   cfg.TrustProxy,
						logger:       cfg.Logger,
					}
					r.Get("/shares", sh.handleListShares)
					r.Post("/shares", sh.handleCreateShare)
					r.Delete("/shares", sh.handleRevokeShares)
					r.Patch("/shares/{id}", sh.handleUpdateShare)
					r.Delete("/shares/{id}", sh.handleRevokeShare)
				}

				if cfg.StorageService != nil {
					sth := &storageHandler{
						storage: cfg.StorageService,
						thumbs:  cfg.ThumbnailManager,
					}
					r.Get("/storage/stats", sth.handleGetStorageStats)
					r.Delete("/storage/thumbnails", sth.handleDeleteThumbnails)
				}
			})
		}
	})

	if spa != nil {
		r.Get("/", spa.ServeHTTP)
		r.Head("/", spa.ServeHTTP)
	}

	return r
}

func handleOpenAPISpec(w http.ResponseWriter, _ *http.Request) {
	w.Header().Set("Content-Type", "application/yaml; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(docs.OpenAPISpec)
}

func handleHealth(cfg ServerConfig) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if cfg.DB != nil {
			pingCtx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
			defer cancel()
			if err := cfg.DB.PingContext(pingCtx); err != nil {
				WriteError(w, domain.WrapError(
					http.StatusServiceUnavailable,
					domain.ErrCodeServiceUnavailable,
					"Base de datos local no disponible.",
					err,
				))
				return
			}
		}

		uptime := int64(time.Since(cfg.StartTime).Seconds())
		if uptime < 0 {
			uptime = 0
		}

		var maxUploadBytes int64
		if cfg.FileService != nil {
			maxUploadBytes = cfg.FileService.MaxUploadBytes()
		}

		WriteJSON(w, http.StatusOK, HealthResponse{
			Status:         "ok",
			Version:        cfg.Version,
			UptimeSeconds:  uptime,
			MaxUploadBytes: maxUploadBytes,
		})
	}
}
