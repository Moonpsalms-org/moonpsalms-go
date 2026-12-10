// Package httpapi owns HTTP routing, OpenAPI-generated transport DTOs, request
// IDs, structured request logs, panic recovery, strict JSON decoding, and public
// error mapping. Gin contexts and HTTP status codes stay within this package;
// business services receive standard context.Context values instead.
// Administrator writes require an exact configured Origin, and protected routes
// authenticate a live database session before passing identity through context.
// Cookie issuance/removal and bounded per-IP login limiting stay in this package;
// password hashing, role checks, and session persistence belong to auth.
// Public list/detail routes consume the caller-defined WorkCatalog interface;
// explicit DTO mapping excludes persistence metadata, constructs media URLs from
// a configured public prefix, and serializes empty arrays as [] rather than null.
//
// Admin aggregate routes consume AdminCatalog; generated nullable types stay
// here and become transport-independent works.PatchField values. Non-nullable
// request properties reject null before decoding pointers. Explicit DTO mapping
// exposes management state without coupling domain models to JSON responses.
// Metadata enrichment validates input and work existence before fetching a
// suggestion, then invokes works to preview or fill unlocked blanks. It never
// holds a work transaction during external HTTP I/O; upstream errors are safely
// classified before entering public error mapping.
//
// NewRouter installs RequestID before RequestLog and Recover. Request IDs are
// available through RequestIDFromContext for downstream correlation. Handlers
// pass errors to WriteError once, before writing a response; only unclassified
// errors are logged there, with internal details excluded from the response.
// The health check keeps its dedicated status response even when the database
// is unavailable. API models are generated from api/openapi.yaml with
// just api-generate and must not be edited by hand.
package httpapi
