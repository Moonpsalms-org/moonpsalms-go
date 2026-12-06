-- name: GetMirrorBySource :one
SELECT *
FROM download_mirrors
WHERE provider = $1 AND source_key = $2
FOR UPDATE;

-- name: CreateImportedMirror :one
INSERT INTO download_mirrors (
  release_id,
  provider,
  source_key,
  files,
  sort_order
)
VALUES (
  $1, $2, $3, $4, $5
)
RETURNING *;

-- name: UpdateImportedMirror :execrows
UPDATE download_mirrors
SET
  url = NULL,
  files = sqlc.arg(files)::jsonb,
  updated_at = now()
WHERE id = sqlc.arg(id)
  AND NOT ('endpoints' = ANY(locked_fields))
  AND (
    url IS NOT NULL
    OR files IS DISTINCT FROM sqlc.arg(files)::jsonb
  );
