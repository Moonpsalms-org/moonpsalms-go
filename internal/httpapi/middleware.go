package httpapi

import (
	"errors"
	"log/slog"
	"net/http"
	"runtime/debug"
	"time"

	"github.com/gin-gonic/gin"
)

// RequestLog records the method, path, status, and duration after each request completes.
func RequestLog(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		start := time.Now()
		c.Next()
		logger.InfoContext(c.Request.Context(), "http request", "request_id", RequestIDFromContext(c.Request.Context()), "method", c.Request.Method, "path", c.Request.URL.Path, "status", c.Writer.Status(), "duration", time.Since(start))
	}
}

// Recover logs panics and writes HTTP 500 only before a response has started.
// Abort-handler panics propagate to net/http unchanged.
func Recover(logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		defer func() {
			if r := recover(); r != nil {
				if err, ok := r.(error); ok && errors.Is(err, http.ErrAbortHandler) {
					panic(r)
				}
				logger.ErrorContext(c.Request.Context(), "http panic recovered", "request_id", RequestIDFromContext(c.Request.Context()), "panic", r, "stack", string(debug.Stack()))
				if c.Writer.Written() {
					c.Abort()
					return
				}
				writeErrorResponse(c, http.StatusInternalServerError, ErrorResponse{Code: "internal_error", Message: "internal server error"})
			}
		}()
		c.Next()
	}
}
