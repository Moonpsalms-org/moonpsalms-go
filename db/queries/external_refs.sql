-- name: FindWorkIdentity :one
SELECT entity_id
FROM external_source_refs
WHERE entity_type = 'work'
  AND external_entity_kind = 'work'
  AND source = $1
  AND external_id = $2;

-- name: InsertImportedRef :execrows
INSERT INTO external_source_refs (
  entity_type,
  entity_id,
  source,
  external_entity_kind,
  external_id
)
VALUES ('work', $1, $2, $3, $4)
ON CONFLICT (entity_type, entity_id, source, external_entity_kind, external_id) DO NOTHING;

-- name: DeleteStaleImportedRefs :execrows
DELETE FROM external_source_refs r
WHERE r.entity_type = 'work'
  AND r.entity_id = sqlc.arg(entity_id)
  AND r.origin = 'import'
  AND NOT EXISTS (
    SELECT 1
    FROM jsonb_to_recordset(sqlc.arg(refs)::jsonb)
      AS incoming(source text, entity_kind text, external_id text)
    WHERE incoming.source = r.source
      AND incoming.entity_kind = r.external_entity_kind
      AND incoming.external_id = r.external_id
  );
