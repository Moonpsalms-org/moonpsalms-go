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
  title = CASE WHEN 'title' = ANY(locked_fields) THEN title ELSE sqlc.arg(title)::text END,
  titles = CASE WHEN 'titles' = ANY(locked_fields) THEN titles ELSE sqlc.arg(titles)::jsonb END,
  aliases = CASE WHEN 'aliases' = ANY(locked_fields) THEN aliases ELSE sqlc.arg(aliases)::text[] END,
  intros = CASE WHEN 'intros' = ANY(locked_fields) THEN intros ELSE sqlc.arg(intros)::jsonb END,
  release_date = CASE WHEN 'release_date' = ANY(locked_fields) THEN release_date ELSE sqlc.narg(release_date)::text END,
  companies = CASE WHEN 'companies' = ANY(locked_fields) THEN companies ELSE sqlc.arg(companies)::jsonb END,
  official_links = CASE WHEN 'official_links' = ANY(locked_fields) THEN official_links ELSE sqlc.arg(official_links)::jsonb END,
  content_rating = CASE WHEN 'content_rating' = ANY(locked_fields) THEN content_rating ELSE sqlc.arg(content_rating)::text END,
  field_provenance = sqlc.arg(field_provenance)::jsonb,
  last_import_hash = sqlc.narg(last_import_hash)::text,
  updated_at = CASE
    WHEN title IS DISTINCT FROM (CASE WHEN 'title' = ANY(locked_fields) THEN title ELSE sqlc.arg(title)::text END)
      OR titles IS DISTINCT FROM (CASE WHEN 'titles' = ANY(locked_fields) THEN titles ELSE sqlc.arg(titles)::jsonb END)
      OR aliases IS DISTINCT FROM (CASE WHEN 'aliases' = ANY(locked_fields) THEN aliases ELSE sqlc.arg(aliases)::text[] END)
      OR intros IS DISTINCT FROM (CASE WHEN 'intros' = ANY(locked_fields) THEN intros ELSE sqlc.arg(intros)::jsonb END)
      OR release_date IS DISTINCT FROM (CASE WHEN 'release_date' = ANY(locked_fields) THEN release_date ELSE sqlc.narg(release_date)::text END)
      OR companies IS DISTINCT FROM (CASE WHEN 'companies' = ANY(locked_fields) THEN companies ELSE sqlc.arg(companies)::jsonb END)
      OR official_links IS DISTINCT FROM (CASE WHEN 'official_links' = ANY(locked_fields) THEN official_links ELSE sqlc.arg(official_links)::jsonb END)
      OR content_rating IS DISTINCT FROM (CASE WHEN 'content_rating' = ANY(locked_fields) THEN content_rating ELSE sqlc.arg(content_rating)::text END)
      OR field_provenance IS DISTINCT FROM sqlc.arg(field_provenance)::jsonb
    THEN now()
    ELSE updated_at
  END
WHERE id = sqlc.arg(id)
  AND (
    last_import_hash IS DISTINCT FROM sqlc.narg(last_import_hash)::text
    OR title IS DISTINCT FROM (CASE WHEN 'title' = ANY(locked_fields) THEN title ELSE sqlc.arg(title)::text END)
    OR titles IS DISTINCT FROM (CASE WHEN 'titles' = ANY(locked_fields) THEN titles ELSE sqlc.arg(titles)::jsonb END)
    OR aliases IS DISTINCT FROM (CASE WHEN 'aliases' = ANY(locked_fields) THEN aliases ELSE sqlc.arg(aliases)::text[] END)
    OR intros IS DISTINCT FROM (CASE WHEN 'intros' = ANY(locked_fields) THEN intros ELSE sqlc.arg(intros)::jsonb END)
    OR release_date IS DISTINCT FROM (CASE WHEN 'release_date' = ANY(locked_fields) THEN release_date ELSE sqlc.narg(release_date)::text END)
    OR companies IS DISTINCT FROM (CASE WHEN 'companies' = ANY(locked_fields) THEN companies ELSE sqlc.arg(companies)::jsonb END)
    OR official_links IS DISTINCT FROM (CASE WHEN 'official_links' = ANY(locked_fields) THEN official_links ELSE sqlc.arg(official_links)::jsonb END)
    OR content_rating IS DISTINCT FROM (CASE WHEN 'content_rating' = ANY(locked_fields) THEN content_rating ELSE sqlc.arg(content_rating)::text END)
    OR field_provenance IS DISTINCT FROM sqlc.arg(field_provenance)::jsonb
  );
