// Package works owns the domain rules and transactional write paths for works,
// resource releases, download mirrors, and external source references.
//
// Write operations run inside store.WithTx and acquire a FOR UPDATE lock on the
// parent work row before modifying child records. Import updates resolve field
// locks on source columns before deriving dependent release attributes and skip
// soft-deleted tombstones without reviving them.
package works
