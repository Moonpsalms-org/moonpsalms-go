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
  display_group = sqlc.arg(display_group)::text,
  resource_role = sqlc.arg(resource_role)::text,
  title = sqlc.arg(title)::text,
  localization_type = sqlc.arg(localization_type)::text,
  languages = sqlc.arg(languages)::text[],
  platform = sqlc.arg(platform)::text,
  game_version = sqlc.narg(game_version)::text,
  localization_groups = sqlc.arg(localization_groups)::text[],
  edition_tags = sqlc.arg(edition_tags)::text[],
  censorship = sqlc.arg(censorship)::text,
  updated_at = now()
WHERE id = sqlc.arg(id)
  AND (
    display_group IS DISTINCT FROM sqlc.arg(display_group)::text
    OR resource_role IS DISTINCT FROM sqlc.arg(resource_role)::text
    OR title IS DISTINCT FROM sqlc.arg(title)::text
    OR localization_type IS DISTINCT FROM sqlc.arg(localization_type)::text
    OR languages IS DISTINCT FROM sqlc.arg(languages)::text[]
    OR platform IS DISTINCT FROM sqlc.arg(platform)::text
    OR game_version IS DISTINCT FROM sqlc.narg(game_version)::text
    OR localization_groups IS DISTINCT FROM sqlc.arg(localization_groups)::text[]
    OR edition_tags IS DISTINCT FROM sqlc.arg(edition_tags)::text[]
    OR censorship IS DISTINCT FROM sqlc.arg(censorship)::text
  );
