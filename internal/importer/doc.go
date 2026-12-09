// Package importer decodes and validates versioned JSONL v1.0 export records,
// verifies their ECMAScript-compatible canonical SHA-256 content hashes, and
// streams converted domain aggregates into an Upserter.
//
// Offline staging fields and local storage paths remain isolated in this
// package and are stripped before invoking the domain layer.
package importer
