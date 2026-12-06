package importer

import "errors"

var (
	// ErrUnsupportedSchema indicates that a record uses an unsupported JSONL schema version.
	ErrUnsupportedSchema = errors.New("unsupported schema version")
	// ErrInvalidRecord indicates malformed JSON, invalid field values, or unsupported canonical values.
	ErrInvalidRecord = errors.New("invalid import record")
	// ErrContentHashMismatch indicates that the canonical record differs from its supplied digest.
	ErrContentHashMismatch = errors.New("content_hash mismatch")
)
