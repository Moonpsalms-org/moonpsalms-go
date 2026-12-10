-- name: CountPublishedReleases :one
SELECT count(*) FROM resource_releases
WHERE work_id = $1 AND publication_state = 'published' AND deleted_at IS NULL;

-- name: PublishWork :one
UPDATE works
SET publication_state = 'published',
    published_at = COALESCE(published_at, NOW()),
    updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: TakeDownWork :one
UPDATE works
SET publication_state = 'taken_down', updated_at = NOW()
WHERE id = $1
RETURNING *;

-- name: PublishEligibleDraftReleases :exec
UPDATE resource_releases r
SET publication_state = 'published',
    published_at = COALESCE(r.published_at, NOW()),
    updated_at = NOW()
WHERE r.work_id = $1 AND r.publication_state = 'draft' AND r.deleted_at IS NULL
  AND EXISTS (
      SELECT 1 FROM download_mirrors m
      WHERE m.release_id = r.id AND m.availability_state = 'active' AND m.deleted_at IS NULL
  );
