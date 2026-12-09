package works

import "errors"

var (
	// ErrNotFound indicates that a work is absent or not publicly visible.
	ErrNotFound = errors.New("work not found")
	// ErrConflict indicates that an import identity belongs to another entity.
	ErrConflict = errors.New("import identity conflict")
	// ErrInvalidImport indicates that an aggregate violates the import preconditions.
	ErrInvalidImport             = errors.New("invalid import aggregate")
	ErrInvalidMedia              = errors.New("invalid media")
	ErrPublishRequirementsNotMet = errors.New("publish requirements not met")
)

// PublishRequirementsError identifies missing publication prerequisites.
type PublishRequirementsError struct{ Missing []string }

func (e *PublishRequirementsError) Error() string { return ErrPublishRequirementsNotMet.Error() }
func (e *PublishRequirementsError) Unwrap() error { return ErrPublishRequirementsNotMet }

// MediaNotCommittedError confirms that a media write did not commit. Other write
// errors may have an uncertain commit outcome and require a storage-key lookup
// before the uploaded object can be removed.
type MediaNotCommittedError struct{ Err error }

func (e *MediaNotCommittedError) Error() string { return e.Err.Error() }
func (e *MediaNotCommittedError) Unwrap() error { return e.Err }
