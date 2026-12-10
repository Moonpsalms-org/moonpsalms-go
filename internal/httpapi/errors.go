package httpapi

import (
	"errors"
	"fmt"
	"log/slog"
	"math"
	"net/http"
	"strconv"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/auth"
	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/metadata"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

// InvalidRequestError marks parameter validation or JSON decoding failures as HTTP 400.
// Fields contains optional public field messages; Err is retained for errors.Is/As
// and is never sent to the client.
type InvalidRequestError struct {
	Fields map[string]string
	Err    error
}

func (e *InvalidRequestError) Error() string {
	if e.Err != nil {
		return fmt.Sprintf("invalid request: %v", e.Err)
	}
	return "invalid request"
}

func (e *InvalidRequestError) Unwrap() error { return e.Err }

// WriteError maps a handler error to the public error contract and aborts the
// remaining handlers. Unclassified errors are logged once without exposing details.
// Call it before writing any response bytes.
func WriteError(c *gin.Context, logger *slog.Logger, err error) {
	var invalid *InvalidRequestError
	var validation *works.ValidationError
	var limited *RateLimitError
	var publish *works.PublishRequirementsError
	switch {
	case errors.Is(err, metadata.ErrRateLimited):
		writeErrorResponse(c, http.StatusServiceUnavailable, ErrorResponse{Code: "service_unavailable", Message: "metadata service is temporarily unavailable"})
	case errors.Is(err, metadata.ErrUpstreamAuth) || errors.Is(err, metadata.ErrUpstream):
		writeErrorResponse(c, http.StatusBadGateway, ErrorResponse{Code: "bad_gateway", Message: "metadata upstream is unavailable"})
	case errors.Is(err, metadata.ErrInvalidInput):
		fields := map[string]string{"source": "source or external_id is invalid"}
		writeErrorResponse(c, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "invalid request", Fields: &fields})
	case errors.Is(err, works.ErrPublishRequirementsNotMet):
		missing := []string{}
		if errors.As(err, &publish) {
			missing = append(missing, publish.Missing...)
		}
		writeErrorResponse(c, http.StatusUnprocessableEntity, ErrorResponse{Code: "publish_requirements_not_met", Message: "publish requirements not met", Missing: &missing})
	case errors.Is(err, media.ErrUnavailable):
		writeErrorResponse(c, http.StatusServiceUnavailable, ErrorResponse{Code: "media_unavailable", Message: "media storage is not configured"})
	case errors.Is(err, media.ErrInvalidImage) || errors.Is(err, works.ErrInvalidMedia):
		writeErrorResponse(c, http.StatusBadRequest, ErrorResponse{Code: "invalid_request", Message: "invalid media request"})
	case errors.Is(err, auth.ErrUnauthenticated):
		clearSessionCookie(c)
		writeErrorResponse(c, http.StatusUnauthorized, ErrorResponse{Code: "unauthenticated", Message: "unauthenticated"})
	case errors.Is(err, auth.ErrForbidden):
		writeErrorResponse(c, http.StatusForbidden, ErrorResponse{Code: "forbidden", Message: "forbidden"})
	case errors.As(err, &limited):
		seconds := max(1, int(math.Ceil(limited.RetryAfter.Seconds())))
		c.Header("Retry-After", strconv.Itoa(seconds))
		writeErrorResponse(c, http.StatusTooManyRequests, ErrorResponse{Code: "rate_limited", Message: "rate limited"})
	case errors.As(err, &invalid):
		response := ErrorResponse{Code: "invalid_request", Message: "invalid request"}
		if len(invalid.Fields) > 0 {
			response.Fields = &invalid.Fields
		}
		writeErrorResponse(c, http.StatusBadRequest, response)
	case errors.Is(err, works.ErrInvalidRequest):
		response := ErrorResponse{Code: "invalid_request", Message: "invalid request"}
		if errors.As(err, &validation) {
			fields := map[string]string{validation.Field: validation.Message}
			response.Fields = &fields
		}
		writeErrorResponse(c, http.StatusBadRequest, response)
	case errors.Is(err, works.ErrLastActiveMirror):
		writeErrorResponse(c, http.StatusConflict, ErrorResponse{Code: "last_active_mirror", Message: "last active mirror"})
	case errors.Is(err, works.ErrConflict):
		writeErrorResponse(c, http.StatusConflict, ErrorResponse{Code: "conflict", Message: "conflict"})
	case errors.Is(err, works.ErrNotFound) || errors.Is(err, metadata.ErrNotFound):
		writeErrorResponse(c, http.StatusNotFound, ErrorResponse{Code: "not_found", Message: "not found"})
	default:
		logger.ErrorContext(c.Request.Context(), "http request failed", "request_id", RequestIDFromContext(c.Request.Context()), "err", err)
		writeErrorResponse(c, http.StatusInternalServerError, ErrorResponse{Code: "internal_error", Message: "internal server error"})
	}
}

func writeErrorResponse(c *gin.Context, status int, response ErrorResponse) {
	response.RequestId = RequestIDFromContext(c.Request.Context())
	c.AbortWithStatusJSON(status, response)
}
