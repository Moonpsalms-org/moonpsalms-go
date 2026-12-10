// Package metadata fetches one explicitly identified external work and returns
// normalized suggestions. It uses only the standard library and never reads or
// writes persistence, object storage, offline search, or staging caches.
//
// Sources have fixed trusted origins; only positive numeric IDs (VNDB: v-prefixed)
// enter request paths. Trusted Options may override origins for tests. Redirects
// are disabled, requests are bounded by caller cancellation and a 15-second
// timeout, and response bodies are limited to 2 MiB. Errors never retain raw
// transport errors or response bodies. Configured credential values are redacted
// from upstream suggestion strings before returning them to callers.
package metadata
