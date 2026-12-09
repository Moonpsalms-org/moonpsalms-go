// Package httpapi owns HTTP routing, OpenAPI-generated transport DTOs, request
// IDs, structured request logs, panic recovery, strict JSON decoding, and public
// error mapping. Gin contexts and HTTP status codes stay within this package;
// business services receive standard context.Context values instead.
//
// NewRouter installs RequestID before RequestLog and Recover. Request IDs are
// available through RequestIDFromContext for downstream correlation. Handlers
// pass errors to WriteError once, before writing a response; only unclassified
// errors are logged there, with internal details excluded from the response.
// The health check keeps its dedicated status response even when the database
// is unavailable. API models are generated from api/openapi.yaml with
// just api-generate and must not be edited by hand.
package httpapi
