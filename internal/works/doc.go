// Package works owns public catalog reads, domain rules, and transactional write
// paths for works, resource releases, download mirrors, and external references.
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
package works
