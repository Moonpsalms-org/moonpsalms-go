-- name: CreateImportedWork :one
INSERT INTO works (
  work_key,
  slug,
  channel,
  title,
  titles,
  aliases,
  intros,
  release_date,
  companies,
  official_links,
  content_rating,
  field_provenance,
  last_import_hash
)
VALUES (
  $1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13
)
ON CONFLICT (work_key) DO NOTHING
RETURNING *;

-- name: LockWorkByKey :one
SELECT *
FROM works
WHERE work_key = $1
FOR UPDATE;

-- name: UpdateImportedWork :execrows
UPDATE works
SET
  title = sqlc.arg(title)::text,
  titles = sqlc.arg(titles)::jsonb,
  aliases = sqlc.arg(aliases)::text[],
  intros = sqlc.arg(intros)::jsonb,
  release_date = sqlc.narg(release_date)::text,
  companies = sqlc.arg(companies)::jsonb,
  official_links = sqlc.arg(official_links)::jsonb,
  content_rating = sqlc.arg(content_rating)::text,
  field_provenance = sqlc.arg(field_provenance)::jsonb,
  last_import_hash = sqlc.narg(last_import_hash)::text,
  updated_at = now()
WHERE id = sqlc.arg(id)
  AND (
    title IS DISTINCT FROM sqlc.arg(title)::text
    OR titles IS DISTINCT FROM sqlc.arg(titles)::jsonb
    OR aliases IS DISTINCT FROM sqlc.arg(aliases)::text[]
    OR intros IS DISTINCT FROM sqlc.arg(intros)::jsonb
    OR release_date IS DISTINCT FROM sqlc.narg(release_date)::text
    OR companies IS DISTINCT FROM sqlc.arg(companies)::jsonb
    OR official_links IS DISTINCT FROM sqlc.arg(official_links)::jsonb
    OR content_rating IS DISTINCT FROM sqlc.arg(content_rating)::text
    OR field_provenance IS DISTINCT FROM sqlc.arg(field_provenance)::jsonb
  );

-- name: UpdateLastImportHash :exec
UPDATE works
SET last_import_hash = sqlc.narg(last_import_hash)::text
WHERE id = sqlc.arg(id)
  AND last_import_hash IS DISTINCT FROM sqlc.narg(last_import_hash)::text;
