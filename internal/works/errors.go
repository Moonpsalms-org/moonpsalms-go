package works

import "errors"

var (
	// ErrNotFound indicates that a work is absent or not publicly visible.
	ErrNotFound = errors.New("work not found")
	// ErrConflict indicates that an import identity belongs to another entity.
	ErrConflict = errors.New("import identity conflict")
	// ErrInvalidImport indicates that an aggregate violates the import preconditions.
	ErrInvalidImport = errors.New("invalid import aggregate")
)
