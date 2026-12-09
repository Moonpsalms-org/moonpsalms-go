package httpapi

import (
	"context"
	"log/slog"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
)

// Pinger checks database liveness and must honor ctx cancellation and deadlines.
// Implementations must support concurrent calls; the health handler supplies a two-second timeout.
type Pinger interface {
	Ping(ctx context.Context) error
}

// SetReleaseMode configures Gin before constructing any production handlers.
func SetReleaseMode() { gin.SetMode(gin.ReleaseMode) }

// NewRouter returns an HTTP handler with request logging, panic recovery, and database health checks.
// Configure the mode before constructing handlers or serving concurrent requests.
func NewRouter(pinger Pinger, logger *slog.Logger) http.Handler {
	router := gin.New()
	router.Use(RequestID(), RequestLog(logger), Recover(logger))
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
	return router
}
