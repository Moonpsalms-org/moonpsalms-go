package httpapi

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

// Pinger checks database liveness and must honor ctx cancellation and deadlines.
// Implementations must support concurrent calls; the health handler supplies a two-second timeout.
type Pinger interface {
	Ping(ctx context.Context) error
}

// WorkCatalog reads visible domain data and must honor context cancellation.
// Implementations must support concurrent calls and return caller-owned results.
type WorkCatalog interface {
	ListPublicWorks(context.Context, works.PublicWorkFilter) (works.PublicWorkList, error)
	GetPublicWorkBySlug(context.Context, string) (works.PublicWork, error)
}

// SessionService manages identities and opaque tokens without HTTP dependencies.
// Implementations must support concurrent calls and honor context cancellation.
// Login and Authenticate return active administrators only; invalid credentials
// or sessions return auth.ErrUnauthenticated, and verified non-admins return
// auth.ErrForbidden. Raw tokens must never be logged.
type SessionService interface {
	Login(context.Context, string, string) (auth.Session, error)
	Authenticate(context.Context, string) (auth.User, error)
	Logout(context.Context, string) error
}

// MediaManager handles media I/O outside works-owned database transactions.
// Implementations must honor context cancellation and support concurrent calls.
type MediaManager interface {
	Upload(context.Context, io.Reader, media.UploadOptions) (works.ManagedMedia, error)
	Update(context.Context, string, works.MediaUpdate) (works.ManagedMedia, error)
	Delete(context.Context, string) error
}

// RouterOptions contains validated server configuration. Cookie security must be
// set explicitly from config.LoadServer, whose default is true. Nil trusted
// proxies disables trust in all forwarded client IP headers.
type RouterOptions struct {
	PublicMediaBaseURL  string
	AllowedOrigins      []string
	SessionCookieSecure bool
	TrustedProxies      []string
	MetadataFetcher     MetadataFetcher
}

// SetReleaseMode configures Gin before constructing any production handlers.
func SetReleaseMode() { gin.SetMode(gin.ReleaseMode) }

// NewRouter installs health, public queries and protected administrator routes,
// with request logging and panic recovery. Services must be non-nil for routes
// that callers serve; an unavailable MediaManager may be nil.
// Options come from config.LoadServer; an empty media prefix defaults to /media.
// Configure the mode before constructing handlers or serving concurrent requests.
func NewRouter(pinger Pinger, catalog WorkCatalog, sessions SessionService, mediaService MediaManager, adminService AdminCatalog, options RouterOptions, logger *slog.Logger) (http.Handler, error) {
	router := gin.New()
	if err := router.SetTrustedProxies(options.TrustedProxies); err != nil {
		return nil, err
	}
	router.Use(RequestID(), RequestLog(logger), Recover(logger), cookiePolicy(options.SessionCookieSecure), RequireAdminOrigin(options.AllowedOrigins, logger))
	registerPublicWorks(router, catalog, options.PublicMediaBaseURL, logger)
	registerSessions(router, sessions, logger)
	registerMedia(router, mediaService, sessions, options.PublicMediaBaseURL, logger)
	registerAdmin(router, adminService, sessions, options.PublicMediaBaseURL, logger)
	registerMetadata(router, adminService, options.MetadataFetcher, sessions, options.PublicMediaBaseURL, logger)
	router.NoRoute(func(c *gin.Context) {
		writeErrorResponse(c, http.StatusNotFound, ErrorResponse{Code: "not_found", Message: "not found"})
	})
	router.GET("/healthz", func(c *gin.Context) {
		ctx, cancel := context.WithTimeout(c.Request.Context(), 2*time.Second)
		defer cancel()
		if err := pinger.Ping(ctx); err != nil {
			logger.WarnContext(c.Request.Context(), "database health check failed", "request_id", RequestIDFromContext(c.Request.Context()), "err", err)
			c.JSON(http.StatusServiceUnavailable, gin.H{"status": "unavailable"})
			return
		}
		c.JSON(http.StatusOK, gin.H{"status": "ok"})
	})
	return router, nil
}
