-- name: LockMediaWork :one
SELECT * FROM works WHERE id=$1 AND deleted_at IS NULL FOR UPDATE;

-- name: GetManagedMedia :one
SELECT * FROM media_assets WHERE id=$1 AND deleted_at IS NULL;

-- name: FindMediaSource :one
SELECT * FROM media_assets WHERE work_id=$1 AND source_url=$2;

-- name: MediaStorageKeyExists :one
SELECT EXISTS (SELECT 1 FROM media_assets WHERE storage_key=$1);

-- name: HasValidCover :one
SELECT EXISTS (SELECT 1 FROM media_assets WHERE work_id=$1 AND id=$2 AND deleted_at IS NULL);

-- name: InsertMedia :one
INSERT INTO media_assets (work_id,role,storage_key,content_type,size_bytes,width,height,sha256,safety_level,origin,source_url,source_provider,sort_order)
VALUES ($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING *;

-- name: BindWorkCover :exec
UPDATE works SET cover_media_id=sqlc.narg(cover_id)::bigint,
 locked_fields=CASE WHEN sqlc.arg(lock_cover)::boolean AND NOT ('cover_media_id'=ANY(locked_fields)) THEN array_append(locked_fields,'cover_media_id') ELSE locked_fields END,
 updated_at=CASE WHEN cover_media_id IS DISTINCT FROM sqlc.narg(cover_id)::bigint THEN NOW() ELSE updated_at END WHERE id=sqlc.arg(work_id);

-- name: TouchMediaWork :exec
UPDATE works SET updated_at=NOW() WHERE id=$1;

-- name: UpdateManagedMedia :one
UPDATE media_assets SET safety_level=$2,sort_order=$3,updated_at=NOW() WHERE id=$1 RETURNING *;

-- name: SoftDeleteMedia :exec
UPDATE media_assets SET deleted_at=NOW(),updated_at=NOW() WHERE id=$1;
