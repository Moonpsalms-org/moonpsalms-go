// Package objstore adapts the two required S3-compatible object operations.
// Clients borrow immutable explicit endpoint/credential configuration and support
// concurrent calls. Every request honors caller cancellation; Put uses a sized,
// replayable byte reader so retries do not require streaming chunk encoding.
// The adapter never reads AWS profile files or supplies media database writes.
package objstore
