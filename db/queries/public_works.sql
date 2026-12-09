-- name: CountPublicWorks :one
SELECT count(*) FROM works w
WHERE w.publication_state = 'published' AND w.deleted_at IS NULL
  AND (sqlc.narg(channel)::text IS NULL OR w.channel = sqlc.narg(channel)::text)
  AND (sqlc.narg(content_rating)::text IS NULL OR w.content_rating = sqlc.narg(content_rating)::text)
  AND (sqlc.narg(keyword)::text IS NULL
       OR w.title ILIKE sqlc.narg(keyword)::text ESCAPE '\'
       OR EXISTS (SELECT 1 FROM unnest(w.aliases) AS alias WHERE alias ILIKE sqlc.narg(keyword)::text ESCAPE '\'));

-- name: ListPublicWorks :many
SELECT w.id, w.slug, w.channel, w.title, w.content_rating, w.release_date, w.updated_at,
       cm.id AS cover_id, cm.storage_key AS cover_storage_key, cm.content_type AS cover_content_type,
       cm.width AS cover_width, cm.height AS cover_height, cm.safety_level AS cover_safety_level
FROM works w
LEFT JOIN media_assets cm ON cm.work_id = w.id AND cm.id = w.cover_media_id AND cm.deleted_at IS NULL
WHERE w.publication_state = 'published' AND w.deleted_at IS NULL
  AND (sqlc.narg(channel)::text IS NULL OR w.channel = sqlc.narg(channel)::text)
  AND (sqlc.narg(content_rating)::text IS NULL OR w.content_rating = sqlc.narg(content_rating)::text)
  AND (sqlc.narg(keyword)::text IS NULL
       OR w.title ILIKE sqlc.narg(keyword)::text ESCAPE '\'
       OR EXISTS (SELECT 1 FROM unnest(w.aliases) AS alias WHERE alias ILIKE sqlc.narg(keyword)::text ESCAPE '\'))
ORDER BY w.updated_at DESC, w.id DESC
LIMIT sqlc.arg(page_size)::bigint OFFSET sqlc.arg(page_offset)::bigint;

-- name: GetPublicWorkBySlug :one
SELECT * FROM works
WHERE slug = $1 AND publication_state = 'published' AND deleted_at IS NULL;

-- name: ListPublicWorkMedia :many
SELECT * FROM media_assets
WHERE work_id = $1 AND deleted_at IS NULL
ORDER BY sort_order ASC, created_at ASC, id ASC;

-- name: ListPublicReleases :many
SELECT * FROM resource_releases
WHERE work_id = $1 AND publication_state = 'published' AND deleted_at IS NULL
ORDER BY sort_order ASC, created_at ASC, id ASC;

-- name: ListPublicMirrors :many
SELECT m.* FROM download_mirrors m
JOIN resource_releases r ON r.id = m.release_id
WHERE r.work_id = $1 AND r.publication_state = 'published' AND r.deleted_at IS NULL
  AND m.availability_state = 'active' AND m.deleted_at IS NULL
ORDER BY m.sort_order ASC, m.created_at ASC, m.id ASC;
