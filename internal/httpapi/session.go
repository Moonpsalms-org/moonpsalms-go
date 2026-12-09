package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/auth"
)

// SessionCookieName is the sole administrator session Cookie name.
const SessionCookieName = "moon_admin_session"
const cookieSecureKey = "httpapi.session_cookie_secure"

type adminIdentityKey struct{}

// AdminFromContext returns the identity authenticated by RequireAdmin.
func AdminFromContext(ctx context.Context) (auth.User, bool) {
	user, ok := ctx.Value(adminIdentityKey{}).(auth.User)
	return user, ok
}

func cookiePolicy(secure bool) gin.HandlerFunc {
	return func(c *gin.Context) { c.Set(cookieSecureKey, secure); c.Next() }
}

func sessionCookie(c *gin.Context, value string, expires time.Time, maxAge int) {
	secure := true
	if value, ok := c.Get(cookieSecureKey); ok {
		secure = value.(bool)
	}
	http.SetCookie(c.Writer, &http.Cookie{
		Name: SessionCookieName, Value: value, Path: "/",
		Expires: expires, MaxAge: maxAge, HttpOnly: true,
		Secure: secure, SameSite: http.SameSiteLaxMode,
	})
}

func clearSessionCookie(c *gin.Context) { sessionCookie(c, "", time.Unix(1, 0), -1) }

// RequireAdminOrigin checks exact configured origins on every admin write,
// including login/logout and unmatched admin paths. It never trusts Host or
// forwarded headers to determine allowed origins.
func RequireAdminOrigin(allowedOrigins []string, logger *slog.Logger) gin.HandlerFunc {
	allowed := make(map[string]bool, len(allowedOrigins))
	for _, origin := range allowedOrigins {
		allowed[origin] = true
	}
	return func(c *gin.Context) {
		if strings.HasPrefix(c.Request.URL.Path, "/api/admin/") {
			switch c.Request.Method {
			case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
				origins := c.Request.Header.Values("Origin")
				if len(origins) != 1 || origins[0] == "" || !allowed[origins[0]] {
					WriteError(c, logger, auth.ErrForbidden)
					return
				}
			}
		}
		c.Next()
	}
}

// RequireAdmin authenticates a session Cookie on every request and adds its
// current identity to the standard request context for downstream handlers.
func RequireAdmin(sessions SessionService, logger *slog.Logger) gin.HandlerFunc {
	return func(c *gin.Context) {
		cookie, err := c.Request.Cookie(SessionCookieName)
		if err != nil {
			WriteError(c, logger, auth.ErrUnauthenticated)
			return
		}
		user, err := sessions.Authenticate(c.Request.Context(), cookie.Value)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.Request = c.Request.WithContext(context.WithValue(c.Request.Context(), adminIdentityKey{}, user))
		c.Next()
	}
}

func registerSessions(router *gin.Engine, sessions SessionService, logger *slog.Logger) {
	admin := router.Group("/api/admin")
	limiter := newLoginLimiter()
	admin.POST("/session", limiter.middleware(logger), func(c *gin.Context) {
		var request LoginRequest
		if err := DecodeJSON(c, &request, 4096); err != nil {
			WriteError(c, logger, err)
			return
		}
		fields := make(map[string]string)
		if strings.TrimSpace(request.Username) == "" || !utf8.ValidString(request.Username) || strings.ContainsRune(request.Username, 0) || utf8.RuneCountInString(request.Username) > 64 {
			fields["username"] = "must be a nonempty text username of at most 64 characters"
		}
		if len(request.Password) == 0 || len(request.Password) > 128 {
			fields["password"] = "must contain 1 to 128 bytes"
		}
		if len(fields) > 0 {
			WriteError(c, logger, &InvalidRequestError{Fields: fields})
			return
		}
		session, err := sessions.Login(c.Request.Context(), request.Username, request.Password)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		remaining := int(math.Ceil(time.Until(session.ExpiresAt).Seconds()))
		if remaining <= 0 {
			WriteError(c, logger, errors.New("login returned an expired session"))
			return
		}
		sessionCookie(c, session.Token, session.ExpiresAt, remaining)
		c.JSON(http.StatusOK, LoginResponse{
			User:      AdminUser{Id: session.User.ID, Username: session.User.Username, Role: AdminUserRole(session.User.Role)},
			ExpiresAt: session.ExpiresAt,
		})
	})
	admin.DELETE("/session", RequireAdmin(sessions, logger), func(c *gin.Context) {
		cookie, err := c.Request.Cookie(SessionCookieName)
		if err != nil {
			WriteError(c, logger, auth.ErrUnauthenticated)
			return
		}
		if err := sessions.Logout(c.Request.Context(), cookie.Value); err != nil {
			WriteError(c, logger, err)
			return
		}
		clearSessionCookie(c)
		c.Status(http.StatusNoContent)
	})
}
