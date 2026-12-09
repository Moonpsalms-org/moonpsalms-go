package httpapi

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"

	"github.com/gin-gonic/gin"
)

// DecodeJSON decodes exactly one JSON value into dst, rejects unknown struct
// fields, and limits the entire body, including trailing whitespace, to maxBytes.
// maxBytes must be positive; dst must be a non-nil pointer accepted by json.Decoder.
// Client decoding failures return InvalidRequestError for WriteError to map to 400.
func DecodeJSON(c *gin.Context, dst any, maxBytes int64) error {
	if maxBytes <= 0 {
		return fmt.Errorf("JSON body limit must be positive: %d", maxBytes)
	}
	c.Request.Body = http.MaxBytesReader(c.Writer, c.Request.Body, maxBytes)
	decoder := json.NewDecoder(c.Request.Body)
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(dst); err != nil {
		var invalid *json.InvalidUnmarshalError
		if errors.As(err, &invalid) {
			return err
		}
		return &InvalidRequestError{Err: err}
	}
	if err := decoder.Decode(new(any)); !errors.Is(err, io.EOF) {
		if err == nil {
			err = errors.New("request body must contain exactly one JSON value")
		}
		return &InvalidRequestError{Err: err}
	}
	return nil
}
