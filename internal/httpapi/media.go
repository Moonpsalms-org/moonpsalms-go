package httpapi

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"net/http"
	"strings"

	"github.com/gin-gonic/gin"
	"github.com/sayafx/moonpsalms-go/internal/media"
	"github.com/sayafx/moonpsalms-go/internal/works"
)

func registerMedia(router *gin.Engine, service MediaManager, sessions SessionService, base string, logger *slog.Logger) {
	if strings.TrimSpace(base) == "" {
		base = "/media"
	}
	base = strings.TrimRight(base, "/")
	admin := router.Group("/api/admin", RequireAdmin(sessions, logger))
	admin.POST("/works/:id/media", func(c *gin.Context) {
		c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, media.MaxImageBytes+(64<<10))
		if err := c.Request.ParseMultipartForm(1 << 20); err != nil {
			WriteError(c, logger, &InvalidRequestError{Err: err})
			return
		}
		form := c.Request.MultipartForm
		defer func() {
			if err := form.RemoveAll(); err != nil {
				logger.WarnContext(c.Request.Context(), "remove upload temporary files", "err", err, "request_id", RequestIDFromContext(c.Request.Context()))
			}
		}()
		invalid := false
		for key, values := range form.Value {
			if len(values) != 1 || (key != "role" && key != "safety_level" && key != "set_as_cover") {
				invalid = true
			}
		}
		if len(form.File) != 1 || len(form.File["file"]) != 1 {
			invalid = true
		}
		value := func(key string) string {
			values := form.Value[key]
			if len(values) == 0 {
				return ""
			}
			return values[0]
		}
		role, safety := value("role"), value("safety_level")
		if safety == "" {
			safety = "unrated"
		}
		setCover := false
		if raw := value("set_as_cover"); raw != "" {
			if raw != "true" && raw != "false" {
				invalid = true
			} else {
				setCover = raw == "true"
			}
		}
		if invalid || !works.ValidMediaRole(role) || !works.ValidMediaSafety(safety) || (setCover && role != "cover") {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"media": "file, role, safety_level and set_as_cover must be valid single multipart fields"}})
			return
		}
		file, err := form.File["file"][0].Open()
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		defer func() {
			if err := file.Close(); err != nil {
				logger.WarnContext(c.Request.Context(), "close upload temporary file", "err", err, "request_id", RequestIDFromContext(c.Request.Context()))
			}
		}()
		if service == nil {
			WriteError(c, logger, media.ErrUnavailable)
			return
		}
		asset, err := service.Upload(c.Request.Context(), file, media.UploadOptions{WorkID: c.Param("id"), Role: role, SafetyLevel: safety, SetAsCover: setCover})
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusCreated, adminMediaDTO(asset, base))
	})
	admin.PATCH("/media/:id", func(c *gin.Context) {
		var raw *struct {
			SafetyLevel json.RawMessage `json:"safety_level"`
			SortOrder   json.RawMessage `json:"sort_order"`
			SetAsCover  json.RawMessage `json:"set_as_cover"`
		}
		var request MediaPatch
		if err := DecodeJSON(c, &raw, 4096); err != nil {
			WriteError(c, logger, err)
			return
		}
		if raw == nil {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"body": "must be a JSON object"}})
			return
		}
		for _, field := range []struct {
			name   string
			value  json.RawMessage
			target any
		}{{"safety_level", raw.SafetyLevel, &request.SafetyLevel}, {"sort_order", raw.SortOrder, &request.SortOrder}, {"set_as_cover", raw.SetAsCover, &request.SetAsCover}} {
			if len(field.value) == 0 {
				continue
			}
			if bytes.Equal(bytes.TrimSpace(field.value), []byte("null")) || json.Unmarshal(field.value, field.target) != nil {
				WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{field.name: "must have a non-null value of the declared type"}})
				return
			}
		}
		if request.SetAsCover != nil && !*request.SetAsCover {
			WriteError(c, logger, &InvalidRequestError{Fields: map[string]string{"set_as_cover": "must be true when provided"}})
			return
		}
		patch := works.MediaUpdate{SortOrder: request.SortOrder, SetAsCover: request.SetAsCover != nil}
		if request.SafetyLevel != nil {
			safety := string(*request.SafetyLevel)
			patch.SafetyLevel = &safety
		}
		if service == nil {
			WriteError(c, logger, media.ErrUnavailable)
			return
		}
		asset, err := service.Update(c.Request.Context(), c.Param("id"), patch)
		if err != nil {
			WriteError(c, logger, err)
			return
		}
		c.JSON(http.StatusOK, adminMediaDTO(asset, base))
	})
	admin.DELETE("/media/:id", func(c *gin.Context) {
		if service == nil {
			WriteError(c, logger, media.ErrUnavailable)
			return
		}
		if err := service.Delete(c.Request.Context(), c.Param("id")); err != nil {
			WriteError(c, logger, err)
			return
		}
		c.Status(http.StatusNoContent)
	})
}

func adminMediaDTO(asset works.ManagedMedia, base string) AdminMedia {
	return AdminMedia{Id: asset.ID, WorkId: asset.WorkID, Role: MediaRole(asset.Role), Url: mediaDTO(&asset.PublicMedia, base).Url, ContentType: asset.ContentType, SizeBytes: asset.SizeBytes, Width: asset.Width, Height: asset.Height, SafetyLevel: MediaSafetyLevel(asset.SafetyLevel), SortOrder: asset.SortOrder, CreatedAt: asset.CreatedAt, UpdatedAt: asset.UpdatedAt}
}
