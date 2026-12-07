package works

import "errors"

var (
	// ErrConflict indicates that an import identity belongs to another entity.
	ErrConflict = errors.New("import identity conflict")
	// ErrInvalidImport indicates that an aggregate violates the import preconditions.
	ErrInvalidImport = errors.New("invalid import aggregate")
)
