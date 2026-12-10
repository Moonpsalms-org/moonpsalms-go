// Package importer decodes and validates versioned JSONL v1.0 export records,
// verifies their ECMAScript-compatible canonical SHA-256 content hashes, and
// streams converted domain aggregates into an Upserter.
//
// Offline staging fields and local storage paths remain isolated in this
// package and are stripped before invoking the domain layer.
// Optional media synchronization runs after successful created/updated/unchanged
// upserts, using deduplicated and quota-limited candidates. Per-image failures
// become report warnings; cancellation and deadlines stop the entire run.
// Optional automatic publication follows media sync, including unchanged rows.
// Missing prerequisites are reported without failure. Publication errors retain
// the committed import status, count as failed rows, and allow later rows to run.
package importer
