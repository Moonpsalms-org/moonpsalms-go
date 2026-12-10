-- name: CountAdminWorks :one
SELECT count(*) FROM works w WHERE w.deleted_at IS NULL
AND (sqlc.narg(publication_state)::text IS NULL OR w.publication_state=sqlc.narg(publication_state))
AND (sqlc.narg(channel)::text IS NULL OR w.channel=sqlc.narg(channel))
AND (sqlc.narg(content_rating)::text IS NULL OR w.content_rating=sqlc.narg(content_rating))
AND (sqlc.narg(keyword)::text IS NULL OR w.title ILIKE sqlc.narg(keyword) ESCAPE '\'
 OR EXISTS(SELECT 1 FROM unnest(w.aliases) alias WHERE alias ILIKE sqlc.narg(keyword) ESCAPE '\'));

-- name: ListAdminWorks :many
SELECT w.* FROM works w WHERE w.deleted_at IS NULL
AND (sqlc.narg(publication_state)::text IS NULL OR w.publication_state=sqlc.narg(publication_state))
AND (sqlc.narg(channel)::text IS NULL OR w.channel=sqlc.narg(channel))
AND (sqlc.narg(content_rating)::text IS NULL OR w.content_rating=sqlc.narg(content_rating))
AND (sqlc.narg(keyword)::text IS NULL OR w.title ILIKE sqlc.narg(keyword) ESCAPE '\'
 OR EXISTS(SELECT 1 FROM unnest(w.aliases) alias WHERE alias ILIKE sqlc.narg(keyword) ESCAPE '\'))
ORDER BY w.updated_at DESC,w.id DESC LIMIT sqlc.arg(page_size)::bigint OFFSET sqlc.arg(page_offset)::bigint;

-- name: GetAdminWork :one
SELECT * FROM works WHERE id=$1 AND deleted_at IS NULL;

-- name: ListAdminReleases :many
SELECT * FROM resource_releases WHERE work_id=$1 AND deleted_at IS NULL ORDER BY sort_order,created_at,id;

-- name: ListAdminMirrors :many
SELECT m.* FROM download_mirrors m JOIN resource_releases r ON r.id=m.release_id
WHERE r.work_id=$1 AND r.deleted_at IS NULL AND m.deleted_at IS NULL ORDER BY m.sort_order,m.created_at,m.id;

-- name: ListAdminExternalRefs :many
SELECT e.* FROM external_source_refs e WHERE (e.entity_type='work' AND e.entity_id=$1)
OR (e.entity_type='resource_release' AND e.entity_id IN(SELECT id FROM resource_releases WHERE work_id=$1))
ORDER BY e.entity_type,e.entity_id,e.source,e.external_entity_kind,e.external_id,e.id;

-- name: CreateAdminWork :one
INSERT INTO works(slug,channel,title,titles,aliases,intros,release_date,companies,official_links,content_rating)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10) RETURNING *;

-- name: UpdateAdminWork :one
UPDATE works SET slug=$2,channel=$3,title=$4,titles=$5,aliases=$6,intros=$7,release_date=$8,
companies=$9,official_links=$10,content_rating=$11,cover_media_id=$12,locked_fields=$13,field_provenance=$14,updated_at=NOW()
WHERE id=$1 RETURNING *;

-- name: AllWorkMediaKeys :many
SELECT storage_key FROM media_assets WHERE work_id=$1 ORDER BY storage_key;

-- name: DeleteWorkExternalRefs :exec
DELETE FROM external_source_refs WHERE (entity_type='work' AND entity_id=$1)
OR(entity_type='resource_release' AND entity_id IN(SELECT id FROM resource_releases WHERE work_id=$1));

-- name: HardDeleteWork :exec
DELETE FROM works WHERE id=$1;
-- name: SoftDeleteWork :exec
UPDATE works SET deleted_at=NOW(),updated_at=NOW() WHERE id=$1;

-- name: GetAdminRelease :one
SELECT * FROM resource_releases WHERE id=$1 AND deleted_at IS NULL;
-- name: CreateAdminRelease :one
INSERT INTO resource_releases(work_id,display_group,resource_role,title,localization_type,languages,platform,game_version,localization_groups,edition_tags,censorship,notes,sort_order)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11,$12,$13) RETURNING *;
-- name: UpdateAdminRelease :one
UPDATE resource_releases SET display_group=$2,resource_role=$3,title=$4,localization_type=$5,languages=$6,platform=$7,
game_version=$8,localization_groups=$9,edition_tags=$10,censorship=$11,notes=$12,sort_order=$13,publication_state=$14,
locked_fields=$15,published_at=CASE WHEN $14='published' THEN COALESCE(published_at,NOW()) ELSE published_at END,updated_at=NOW()
WHERE id=$1 RETURNING *;
-- name: SoftDeleteRelease :exec
UPDATE resource_releases SET deleted_at=NOW(),updated_at=NOW() WHERE id=$1;
-- name: DeleteReleaseExternalRefs :exec
DELETE FROM external_source_refs WHERE entity_type='resource_release' AND entity_id=$1;
-- name: HardDeleteRelease :exec
DELETE FROM resource_releases WHERE id=$1;
-- name: ReorderRelease :exec
UPDATE resource_releases SET sort_order=$2,updated_at=NOW() WHERE id=$1 AND sort_order IS DISTINCT FROM $2;

-- name: GetAdminMirror :one
SELECT * FROM download_mirrors WHERE id=$1 AND deleted_at IS NULL;
-- name: LocateMirrorWork :one
SELECT r.work_id,m.release_id FROM download_mirrors m JOIN resource_releases r ON r.id=m.release_id
WHERE m.id=$1 AND m.deleted_at IS NULL AND r.deleted_at IS NULL;
-- name: CreateAdminMirror :one
INSERT INTO download_mirrors(release_id,provider,url,files,extract_code,extract_password,file_size_bytes,note,is_recommended,sort_order,availability_state)
VALUES($1,$2,$3,$4,$5,$6,$7,$8,$9,$10,$11) RETURNING *;
-- name: UpdateAdminMirror :one
UPDATE download_mirrors SET provider=$2,url=$3,files=$4,extract_code=$5,extract_password=$6,file_size_bytes=$7,
note=$8,is_recommended=$9,sort_order=$10,availability_state=$11,locked_fields=$12,updated_at=NOW()
WHERE id=$1 RETURNING *;
-- name: SoftDeleteMirror :exec
UPDATE download_mirrors SET deleted_at=NOW(),updated_at=NOW() WHERE id=$1;
-- name: HardDeleteMirror :exec
DELETE FROM download_mirrors WHERE id=$1;
-- name: ReorderMirror :exec
UPDATE download_mirrors SET sort_order=$2,updated_at=NOW() WHERE id=$1 AND sort_order IS DISTINCT FROM $2;
-- name: CountActivePublicMirrors :one
SELECT count(*) FROM resource_releases r JOIN download_mirrors m ON m.release_id=r.id
WHERE r.work_id=$1 AND r.deleted_at IS NULL AND r.publication_state='published' AND m.deleted_at IS NULL AND m.availability_state='active';
