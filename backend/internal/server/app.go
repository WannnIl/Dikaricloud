package server

import (
	"context"
	"database/sql"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/go-chi/chi/v5"
	chimw "github.com/go-chi/chi/v5/middleware"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/database"
	"dikaricloud/backend/internal/media"
	"dikaricloud/backend/internal/middleware"
	"dikaricloud/backend/internal/modules/admin"
	"dikaricloud/backend/internal/modules/audit"
	"dikaricloud/backend/internal/modules/auth"
	"dikaricloud/backend/internal/modules/nodes"
	"dikaricloud/backend/internal/modules/shares"
	"dikaricloud/backend/internal/modules/trash"
	"dikaricloud/backend/internal/modules/uploads"
	"dikaricloud/backend/internal/pkg/response"
	"dikaricloud/backend/internal/storage"
)

type App struct {
	Cfg         *config.Config
	DB          *sql.DB
	router      http.Handler
	thumbs      *media.ThumbnailService
	uploadsSvc  *uploads.Service
	trashSvc    *trash.Service
	loginLimit  *middleware.RateLimiter
	unlockLimit *middleware.RateLimiter
	publicLimit *middleware.RateLimiter
}

func NewApp(cfg *config.Config) (*App, error) {
	if err := config.EnsureDirectories(cfg); err != nil {
		return nil, err
	}

	db, err := database.Open(cfg.DBPath())
	if err != nil {
		return nil, err
	}

	if err := storage.RecoverFileMoves(context.Background(), db, cfg.DataDir); err != nil {
		_ = db.Close()
		return nil, err
	}

	if err := uploads.RecoverTransientStaging(cfg.UploadsDir()); err != nil {
		log.Printf("[UPLOAD-GC] recover temporary files: %v", err)
	}

	auditSvc := audit.NewService(db)
	authSvc := auth.NewService(db, cfg)

	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := authSvc.BootstrapInitialAdmin(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}

	adminSvc := admin.NewService(db, cfg)
	cleanupCtx, cancelCleanup := context.WithTimeout(context.Background(), 15*time.Second)
	if err := adminSvc.RetryAccountCleanup(cleanupCtx); err != nil {
		log.Printf("[ACCOUNT-GC] recover removed account files: %v", err)
	}
	cancelCleanup()

	thumbsSvc := media.NewThumbnailService(db, cfg)
	nodesSvc := nodes.NewService(db, cfg, thumbsSvc)
	trashSvc := trash.NewService(db, cfg, nodesSvc, thumbsSvc)
	uploadsSvc := uploads.NewService(db, cfg, nodesSvc, thumbsSvc)
	sharesSvc := shares.NewService(db, cfg, nodesSvc)
	sharesSvc.SetUploadStagingReservation(uploadsSvc.ReserveStaging)

	authHandler := auth.NewHandler(authSvc, auditSvc, cfg, auth.RequestContextExtractor{
		ClientIP: middleware.ClientIP,
		IsHTTPS:  middleware.IsHTTPS,
		CurrUser: middleware.CurrentUser,
		CurrSess: middleware.CurrentSessionID,
	})
	trashHandler := trash.NewHandler(trashSvc, auditSvc)
	nodesHandler := nodes.NewHandler(nodesSvc, cfg, thumbsSvc, auditSvc, trashHandler)
	uploadsHandler := uploads.NewHandler(uploadsSvc, cfg, auditSvc)
	sharesHandler := shares.NewHandler(sharesSvc, cfg, thumbsSvc, auditSvc)
	adminHandler := admin.NewHandler(adminSvc, auditSvc)

	proxyExtractor := middleware.NewTrustedProxyExtractor(cfg.TrustedProxies)
	loginLimiter := middleware.NewRateLimiter(cfg.LoginRateLimitPerMin, cfg.LoginRateLimitPerMin)
	unlockLimiter := middleware.NewRateLimiter(cfg.ShareUnlockRateLimitPerMin, cfg.ShareUnlockRateLimitPerMin)
	publicLimiter := middleware.NewRateLimiter(120, 60)

	r := chi.NewRouter()
	r.Use(chimw.Recoverer)
	r.Use(proxyExtractor.Handler)
	r.Use(middleware.SecurityHeadersAndCSRF(middleware.SecurityConfig{
		AllowedOrigins: cfg.CORSAllowedOrigins,
		SessionCookie:  cfg.CookieName,
	}))
	r.Use(middleware.GzipMiddleware)

	r.Route("/api/v1", func(api chi.Router) {
		api.Get("/health", func(w http.ResponseWriter, _ *http.Request) {
			response.JSON(w, http.StatusOK, map[string]any{
				"status":    "ok",
				"timestamp": time.Now().UTC().Format(time.RFC3339),
			})
		})

		// Public Auth & Family Invite Self-Registration
		api.With(loginLimiter.Middleware).Post("/auth/login", authHandler.Login)
		api.With(publicLimiter.Middleware).Get("/auth/invites/{code}", authHandler.GetInvite)
		api.With(loginLimiter.Middleware).Post("/auth/register-invite", authHandler.RegisterInvite)

		// Public Share Guest Access
		api.Route("/public/shares/{token}", func(pub chi.Router) {
			pub.Use(publicLimiter.Middleware)
			pub.Get("/", sharesHandler.PublicGet)
			pub.With(unlockLimiter.Middleware).Post("/unlock", sharesHandler.PublicUnlock)
			pub.Get("/stream", sharesHandler.PublicStream)
			pub.Get("/preview-text", sharesHandler.PublicPreviewText)
			pub.Get("/thumbnail", sharesHandler.PublicThumbnail)
			pub.Get("/download", sharesHandler.PublicDownload)
			pub.Head("/download", sharesHandler.PublicDownload)
		})

		// Authenticated User Routes
		api.Group(func(priv chi.Router) {
			priv.Use(middleware.RequireAuth(cfg.CookieName, authSvc))

			priv.Get("/devices/windows-amd64/download", servePCClient)
			priv.Head("/devices/windows-amd64/download", servePCClient)

			priv.Post("/auth/logout", authHandler.Logout)
			priv.Get("/auth/me", authHandler.Me)
			priv.With(loginLimiter.Middleware).Patch("/auth/profile", authHandler.UpdateProfile)
			priv.With(loginLimiter.Middleware).Patch("/auth/password", authHandler.ChangePassword)
			priv.Get("/auth/sessions", authHandler.ListSessions)
			priv.Delete("/auth/sessions/{id}", authHandler.RevokeSession)
			priv.Post("/auth/2fa/setup", authHandler.SetupTOTP)
			priv.With(loginLimiter.Middleware).Post("/auth/2fa/enable", authHandler.EnableTOTP)
			priv.With(loginLimiter.Middleware).Post("/auth/2fa/disable", authHandler.DisableTOTP)

			priv.Route("/nodes", func(nr chi.Router) {
				nr.Get("/", nodesHandler.List)
				nr.Get("/recent", nodesHandler.Recent)
				nr.Get("/sync-manifest", nodesHandler.SyncManifest)
				nr.Post("/sync-mutation", nodesHandler.SyncMutation)
				nr.Get("/duplicates", nodesHandler.Duplicates)
				nr.Post("/folders", nodesHandler.CreateFolder)
				nr.Post("/files", nodesHandler.CreateFile)
				nr.Post("/move", nodesHandler.Move)
				nr.Post("/copy", nodesHandler.Copy)
				nr.Post("/trash", nodesHandler.MoveToTrash)
				nr.Get("/archive", nodesHandler.Archive)
				nr.Post("/archive", nodesHandler.Archive)
				nr.Get("/{id}", nodesHandler.Get)
				nr.Patch("/{id}", nodesHandler.Rename)
				nr.Patch("/{id}/star", nodesHandler.ToggleStar)
				nr.Put("/{id}/content", nodesHandler.UpdateContent)
				nr.Get("/{id}/sync-blocks", nodesHandler.SyncBlocks)
				nr.Get("/{id}/download", nodesHandler.Download)
				nr.Get("/{id}/stream", nodesHandler.Stream)
				nr.Get("/{id}/preview-text", nodesHandler.PreviewText)
				nr.Get("/{id}/thumbnail", nodesHandler.Thumbnail)
			})

			priv.Route("/uploads", func(ur chi.Router) {
				ur.Post("/batch", uploadsHandler.Batch)
				ur.Post("/init", uploadsHandler.Init)
				ur.Get("/{uploadId}", uploadsHandler.GetStatus)
				ur.Put("/{uploadId}/chunks/{index}", uploadsHandler.UploadChunk)
				ur.Post("/{uploadId}/complete", uploadsHandler.Complete)
				ur.Post("/{uploadId}/sync-complete", uploadsHandler.SyncComplete)
				ur.Delete("/{uploadId}", uploadsHandler.Cancel)
			})

			priv.Route("/trash", func(tr chi.Router) {
				tr.Get("/", trashHandler.List)
				tr.Post("/restore", trashHandler.Restore)
				tr.Delete("/", trashHandler.DeletePermanent)
				tr.Get("/{id}/stream", trashHandler.Stream)
				tr.Get("/{id}/preview-text", trashHandler.PreviewText)
				tr.Get("/{id}/thumbnail", trashHandler.Thumbnail)
			})

			priv.Route("/shares", func(sr chi.Router) {
				sr.Get("/", sharesHandler.List)
				sr.Post("/", sharesHandler.Create)
				sr.Patch("/{id}", sharesHandler.Update)
				sr.Delete("/{id}", sharesHandler.Delete)
				sr.Get("/members", sharesHandler.ListMembers)
				sr.Get("/internal", sharesHandler.ListInternal)
				sr.Post("/internal", sharesHandler.CreateInternal)
				sr.Delete("/internal/{id}", sharesHandler.DeleteInternal)
			})

			priv.Route("/shared-with-me", func(swr chi.Router) {
				swr.Get("/", sharesHandler.ListSharedWithMe)
				swr.Get("/copy", sharesHandler.SharedCopyAvailability)
				swr.Post("/copy", sharesHandler.CopySharedWithMe)
				swr.Post("/archive", sharesHandler.ArchiveSharedWithMe)
				swr.Get("/{shareId}/browse", sharesHandler.BrowseSharedWithMe)
				swr.Get("/{shareId}/stream", sharesHandler.StreamSharedWithMe)
				swr.Get("/{shareId}/preview-text", sharesHandler.PreviewTextSharedWithMe)
				swr.Get("/{shareId}/thumbnail", sharesHandler.ThumbnailSharedWithMe)
				swr.Get("/{shareId}/download", sharesHandler.DownloadSharedWithMe)
				swr.Put("/{shareId}/content", sharesHandler.UpdateContentSharedWithMe)
				swr.Post("/{shareId}/folders", sharesHandler.CreateFolderSharedWithMe)
				swr.Post("/{shareId}/files", sharesHandler.CreateFileSharedWithMe)
				swr.Post("/{shareId}/upload", sharesHandler.UploadFileSharedWithMe)
			})

			// Admin Routes
			priv.Route("/admin", func(ar chi.Router) {
				ar.Use(middleware.RequireAdmin)
				ar.Get("/stats", adminHandler.GetStats)
				ar.Get("/users", adminHandler.ListUsers)
				ar.Post("/users", adminHandler.CreateUser)
				ar.Patch("/users/{id}", adminHandler.UpdateUser)
				ar.Delete("/users/{id}", adminHandler.DeleteUser)
				ar.Get("/audit-logs", adminHandler.ListAuditLogs)
				ar.Get("/invites", adminHandler.ListInvites)
				ar.Post("/invites", adminHandler.CreateInvite)
				ar.Patch("/invites/{id}", adminHandler.UpdateInvite)
				ar.Get("/invites/{id}/redemptions", adminHandler.ListInviteRedemptions)
				ar.Delete("/invites/{id}", adminHandler.DeleteInvite)
				ar.Post("/maintenance/optimize", adminHandler.OptimizeDatabase)
				ar.Post("/maintenance/backup", adminHandler.BackupDatabase)
			})
		})
	})

	// Static SPA fallback when frontend dist exists
	r.NotFound(spaOrJSONNotFound(cfg.FrontendDistDir))

	return &App{
		Cfg:         cfg,
		DB:          db,
		router:      r,
		thumbs:      thumbsSvc,
		uploadsSvc:  uploadsSvc,
		trashSvc:    trashSvc,
		loginLimit:  loginLimiter,
		unlockLimit: unlockLimiter,
		publicLimit: publicLimiter,
	}, nil
}

func (a *App) Router() http.Handler {
	return a.router
}

func (a *App) Close() error {
	a.loginLimit.Close()
	a.unlockLimit.Close()
	a.publicLimit.Close()
	a.uploadsSvc.Stop()
	a.trashSvc.Stop()
	a.thumbs.Stop()
	return a.DB.Close()
}

func spaOrJSONNotFound(distDir string) http.HandlerFunc {
	absDist, err := filepath.Abs(distDir)
	if err != nil {
		absDist = distDir
	}
	indexFile := filepath.Join(absDist, "index.html")
	fileServer := http.FileServer(http.Dir(absDist))

	return func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/api/") {
			response.NotFound(w, "Endpoint API tidak ditemukan.")
			return
		}
		if _, err := os.Stat(indexFile); err != nil {
			response.NotFound(w, "Frontend belum tersedia.")
			return
		}

		const spaCSP = "default-src 'self'; script-src 'self'; style-src 'self' 'unsafe-inline'; img-src 'self' data: blob:; media-src 'self' blob:; connect-src 'self'; object-src 'self'; frame-src 'self'; base-uri 'self'; form-action 'self'; frame-ancestors 'self'"

		cleanRel := strings.TrimPrefix(filepath.Clean(filepath.FromSlash(r.URL.Path)), string(os.PathSeparator))
		candidate := filepath.Join(absDist, cleanRel)
		if cleanRel != "." && !strings.EqualFold(cleanRel, "index.html") {
			if fi, err := os.Stat(candidate); err == nil && !fi.IsDir() {
				if strings.HasPrefix(r.URL.Path, "/assets/") {
					w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
				}
				fileServer.ServeHTTP(w, r)
				return
			}
		}

		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("Content-Security-Policy", spaCSP)
		http.ServeFile(w, r, indexFile)
	}
}
