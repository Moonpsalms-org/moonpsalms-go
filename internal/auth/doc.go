// Package auth owns administrator password hashes and database-backed sessions.
// It has no HTTP or Cookie dependency. Callers own the database pool and pass a
// context to every operation; Service supports concurrent calls.
//
// Argon2id computations use at most four slots per Service. Queued computations
// honor cancellation; a running Argon2id call releases its slot only after it
// finishes. Unknown users are checked against a fixed dummy hash at the same cost.
// Admin reset and session creation lock the user row before changing sessions,
// so a password reset cannot leave a new session authenticated by the old hash.
// Session tokens contain 32 random bytes; only their SHA-256 digests are stored.
// Authentication checks account state, role, and expiry against the database on
// every call, and refreshes last_seen_at at most once per minute.
package auth
