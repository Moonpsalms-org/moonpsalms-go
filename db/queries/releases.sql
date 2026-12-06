-- name: GetReleaseByKey :one
SELECT *
FROM resource_releases
WHERE release_key = $1
FOR UPDATE;

-- name: CreateImportedRelease :one
INSERT INTO resource_releases (
  work_id,
  release_key,
  display_group,
  resource_role,
  title,
  localization_type,
  languages,
  platform,
  game_version,
  localization_groups,
  edition_tags,
  censorship,
  sort_order
)
VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13
)
RETURNING *;

-- name: UpdateImportedRelease :execrows
UPDATE resource_releases
SET
  display_group = CASE WHEN 'display_group' = ANY(locked_fields) THEN display_group ELSE sqlc.arg(display_group)::text END,
  resource_role = CASE WHEN 'resource_role' = ANY(locked_fields) THEN resource_role ELSE sqlc.arg(resource_role)::text END,
  title = CASE WHEN 'title' = ANY(locked_fields) THEN title ELSE sqlc.arg(title)::text END,
  localization_type = CASE WHEN 'localization_type' = ANY(locked_fields) THEN localization_type ELSE sqlc.arg(localization_type)::text END,
  languages = CASE WHEN 'languages' = ANY(locked_fields) THEN languages ELSE sqlc.arg(languages)::text[] END,
  platform = CASE WHEN 'platform' = ANY(locked_fields) THEN platform ELSE sqlc.arg(platform)::text END,
  game_version = CASE WHEN 'game_version' = ANY(locked_fields) THEN game_version ELSE sqlc.narg(game_version)::text END,
  localization_groups = CASE WHEN 'localization_groups' = ANY(locked_fields) THEN localization_groups ELSE sqlc.arg(localization_groups)::text[] END,
  edition_tags = CASE WHEN 'edition_tags' = ANY(locked_fields) THEN edition_tags ELSE sqlc.arg(edition_tags)::text[] END,
  censorship = CASE WHEN 'censorship' = ANY(locked_fields) THEN censorship ELSE sqlc.arg(censorship)::text END,
  updated_at = now()
WHERE id = sqlc.arg(id)
  AND (
    display_group IS DISTINCT FROM (CASE WHEN 'display_group' = ANY(locked_fields) THEN display_group ELSE sqlc.arg(display_group)::text END)
    OR resource_role IS DISTINCT FROM (CASE WHEN 'resource_role' = ANY(locked_fields) THEN resource_role ELSE sqlc.arg(resource_role)::text END)
    OR title IS DISTINCT FROM (CASE WHEN 'title' = ANY(locked_fields) THEN title ELSE sqlc.arg(title)::text END)
    OR localization_type IS DISTINCT FROM (CASE WHEN 'localization_type' = ANY(locked_fields) THEN localization_type ELSE sqlc.arg(localization_type)::text END)
    OR languages IS DISTINCT FROM (CASE WHEN 'languages' = ANY(locked_fields) THEN languages ELSE sqlc.arg(languages)::text[] END)
    OR platform IS DISTINCT FROM (CASE WHEN 'platform' = ANY(locked_fields) THEN platform ELSE sqlc.arg(platform)::text END)
    OR game_version IS DISTINCT FROM (CASE WHEN 'game_version' = ANY(locked_fields) THEN game_version ELSE sqlc.narg(game_version)::text END)
    OR localization_groups IS DISTINCT FROM (CASE WHEN 'localization_groups' = ANY(locked_fields) THEN localization_groups ELSE sqlc.arg(localization_groups)::text[] END)
    OR edition_tags IS DISTINCT FROM (CASE WHEN 'edition_tags' = ANY(locked_fields) THEN edition_tags ELSE sqlc.arg(edition_tags)::text[] END)
    OR censorship IS DISTINCT FROM (CASE WHEN 'censorship' = ANY(locked_fields) THEN censorship ELSE sqlc.arg(censorship)::text END)
  );
