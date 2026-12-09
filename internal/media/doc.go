// Package media validates bounded image uploads and downloads, writes unique
// objects, and delegates all database transactions to works. Images are limited
// to 15 MiB, dimensions of at most 10000, and 40 million pixels. JPEG/PNG/GIF use
// standard decoders; WebP uses RIFF/chunk-header validation and dimension parsing,
// not a full WebP pixel decoder.
//
// Production downloads reject non-public addresses at every DNS resolution and
// dial the checked IP directly, without environment proxies. Each image download
// has a 20-second deadline. Object compensation uses an independent five-second
// context. Uncertain database commits are reconciled by storage key; failed
// reconciliation retains the object for manual investigation. Soft deletion
// retains both object data and source tombstones.
package media
