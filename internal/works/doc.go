// Package works owns public catalog reads, domain rules, and transactional write
// paths for works, resource releases, download mirrors, and external references.
//
// Content IDs cross the package boundary as canonical positive decimal int64
// strings, preserving values above JavaScript's safe integer range. Import
// work_key remains a UUID. Default work slugs are eight-character lowercase
// Base36 codes; existing slugs survive imports, title changes, and tombstones.
// Only initial work INSERT slug conflicts permit a new transaction, at most
// eight attempts. Explicit administrator slugs are never retried.
//
// Public reads expose published, non-deleted works, non-deleted media, published
// non-deleted releases, and active non-deleted mirrors. Empty releases and groups
// are omitted. List counts and pages, and all detail queries, use read-only
// repeatable-read snapshots. Domain values contain storage keys, never HTTP URLs
// for media; transport adapters construct public media URLs.
//
// Write operations run inside store.WithTx and acquire a FOR UPDATE lock on the
// parent work row before modifying child records. Import updates resolve field
// locks on source columns before deriving dependent release attributes and skip
// soft-deleted tombstones without reviving them.
//
// Admin PATCH uses PatchField to distinguish omission, explicit null, and values.
// Normalized no-ops do not write timestamps or locks. Changed import-overwritable
// columns lock; explicit unlocks accept only entity-specific keys. Endpoints are
// validated and updated as a URL/files pair. Published cover and last-active-
// mirror guards execute under the work lock and roll back invalid mutations.
// Once-public entities retain deletion tombstones. Never-public manual rows may
// be hard-deleted; work object cleanup happens only after a confirmed commit.
//
// Manual and import publication share one transaction-local integrity check.
// Automatic publication promotes eligible draft releases in that transaction;
// not-ready attempts roll back their promotions before returning missing items.
// Taken-down works and releases are never automatically republished. Manual
// takedown preserves first-publication history and child states; repeated state
// transitions preserve timestamps.
//
// Metadata fill evaluates blank, unlocked fields in a fixed order. Preview is
// read-only; apply rechecks the latest row under the parent lock. Only actual
// fills update provenance and time; manual locks and content_rating never change.
// The caller completes external metadata requests before entering this package.
//
// Media writes also belong to this package and lock the parent work before any
// asset mutation. Imported sources deduplicate across live rows and tombstones;
// manual cover selection locks cover_media_id. Published covers cannot be
// deleted. Actual display-media changes advance the parent work timestamp.
// MediaNotCommittedError marks known rollbacks; other registration errors may
// require storage-key reconciliation before removing the uploaded object.
package works
