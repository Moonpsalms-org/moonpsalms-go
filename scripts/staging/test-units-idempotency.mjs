#!/usr/bin/env node
import assert from "node:assert/strict";
import { parseArgs } from "node:util";
import { execWithJsonStdin, queryJsonLines } from "./db.mjs";
import {
  prepareBatch, sourceKey, inputHash, LOAD_SQL, cliOptions,
} from "./load-units.mjs";

const CAPTURE_BEFORE = `
LOCK TABLE units IN SHARE ROW EXCLUSIVE MODE;
CREATE TEMP TABLE staging_test_before ON COMMIT DROP AS SELECT * FROM units;
-- Isolate the clean fixture inside this rollback-only transaction.
DELETE FROM reviews;
DELETE FROM work_registry;
DELETE FROM api_cache;
`;

const ASSERT_IDENTITIES = `
DO $test$
BEGIN
  IF (SELECT COUNT(*) FROM units) <> 3389 OR
     (SELECT COUNT(*) FROM units WHERE is_active) <> 3389 THEN
    RAISE EXCEPTION 'Expected exactly 3389 active units';
  END IF;
  IF EXISTS (SELECT FROM staging_test_before b FULL JOIN units u USING (source_key)
    WHERE b.unit_key IS DISTINCT FROM u.unit_key OR b.input_hash IS DISTINCT FROM u.input_hash) THEN
    RAISE EXCEPTION 'unit_key or input_hash changed';
  END IF;
END $test$;
`;

async function fingerprint() {
  return readOnlyRows(`
    SELECT 'units' AS name, COUNT(*) AS count,
      md5(COALESCE(jsonb_agg(to_jsonb(t) ORDER BY unit_key)::text, '[]')) AS digest FROM units t
    UNION ALL SELECT 'reviews', COUNT(*),
      md5(COALESCE(jsonb_agg(to_jsonb(t) ORDER BY unit_key)::text, '[]')) FROM reviews t
    UNION ALL SELECT 'work_registry', COUNT(*),
      md5(COALESCE(jsonb_agg(to_jsonb(t) ORDER BY work_key)::text, '[]')) FROM work_registry t
    UNION ALL SELECT 'api_cache', COUNT(*),
      md5(COALESCE(jsonb_agg(to_jsonb(t) ORDER BY cache_id)::text, '[]')) FROM api_cache t
    ORDER BY name`);
}

async function readOnlyRows(sql) {
  const rows = [];
  await queryJsonLines(`SELECT to_jsonb(result) FROM (${sql}) result;`, row => rows.push(row), { readOnly: true });
  return rows;
}

function shuffled(records) {
  const result = structuredClone(records);
  let state = 20261205;
  for (let i = result.length - 1; i > 0; i--) {
    state ^= state << 13; state ^= state >>> 17; state ^= state << 5;
    const j = (state >>> 0) % (i + 1);
    [result[i], result[j]] = [result[j], result[i]];
  }
  result.forEach((record, i) => {
    record.unit_id = `U${String(i + 9000).padStart(4, "0")}`;
    record.files.reverse();
    record.files.forEach((file, j) => { file.row_id = 100000 + i * 100 + j; });
    // Object insertion order must not affect the hash either.
    result[i] = Object.fromEntries(Object.entries(record).reverse());
  });
  return result;
}

async function runRollback(name, sql, batch, initial) {
  const output = await execWithJsonStdin(sql, batch, { rollback: true });
  assert.deepEqual(await fingerprint(), initial, `${name} did not fully roll back`);
  console.log(`${name}: PASS\n${output}\nrollback: all four table fingerprints unchanged`);
}

async function reordered(records, initial) {
  const reorderedRecords = shuffled(records);
  const hashes = new Map(records.map(record => [sourceKey(record), inputHash(record)]));
  for (const record of reorderedRecords) assert.equal(inputHash(record), hashes.get(sourceKey(record)));
  const batch = prepareBatch(reorderedRecords, { fullSnapshot: true, snapshotId: "test-reordered" });
  await runRollback("reordered", `${CAPTURE_BEFORE}${LOAD_SQL}${ASSERT_IDENTITIES}
SELECT json_build_object('unit_keys_unchanged', COUNT(*), 'input_hashes_unchanged', COUNT(*),
  'unit_ids_changed', COUNT(*) FILTER (WHERE b.parsed->>'unit_id' <> u.parsed->>'unit_id'),
  'file_row_ids_changed', (SELECT COUNT(*) FROM units x, jsonb_array_elements(x.parsed->'files') f
      WHERE (f->>'row_id')::int >= 100000),
  'active', COUNT(*) FILTER (WHERE u.is_active))
FROM units u JOIN staging_test_before b USING (source_key);
`, batch, initial);
}

async function partial(records, initial) {
  const options = cliOptions(["--limit", "20", "--snapshot-id", "test-partial"]);
  const batch = prepareBatch(records, options);
  assert.equal(batch.units.length, 20);
  assert.equal(batch.full_snapshot, false);
  assert.throws(() => prepareBatch(records, { fullSnapshot: true, limit: 20 }), /cannot be combined/);
  await runRollback("partial", `${CAPTURE_BEFORE}${LOAD_SQL}${ASSERT_IDENTITIES}
DO $test$
BEGIN
  IF (SELECT COUNT(*) FROM units WHERE last_seen_snapshot = 'test-partial') <> 20 OR
     (SELECT COUNT(*) FROM units u JOIN staging_test_before b USING (unit_key)
        WHERE NOT EXISTS (SELECT FROM staging_incoming i WHERE i.source_key = u.source_key)
          AND to_jsonb(u) = to_jsonb(b)) <> 3369 THEN
    RAISE EXCEPTION 'Partial import modified unselected units';
  END IF;
END $test$;
SELECT json_build_object('selected', 20, 'unselected_unchanged', 3369,
  'active', (SELECT COUNT(*) FROM units WHERE is_active), 'full_snapshot_with_limit', 'rejected');
`, batch, initial);
}

async function snapshot(records, initial) {
  const changed = structuredClone(records[0]);
  changed.title_primary += " [regression change]";
  // These exact strings exercise COPY quoting and SQL-looking JSON as inert data.
  changed.review_reason = "apostrophe ' double quote \" newline\n\\.\n; SELECT 1; --";
  const batch = prepareBatch([changed, ...records.slice(2)], {
    fullSnapshot: true, snapshotId: "test-missing-and-changed",
  });
  batch.test_changed_source_key = sourceKey(records[0]);
  batch.test_removed_source_key = sourceKey(records[1]);
  const setup = `
CREATE TEMP TABLE staging_test_work ON COMMIT DROP AS
WITH inserted AS (INSERT INTO work_registry (primary_ref, overrides)
  VALUES (NULL, '{"title":"manual override"}'::jsonb) RETURNING *) SELECT * FROM inserted;
INSERT INTO reviews (unit_key, work_key, release_key, resolved_role, match_confidence,
    review_status, decision_source, review_note, reviewed_at, review_basis)
SELECT u.unit_key, w.work_key, 'manual-release', 'main', 'high', 'approved', 'human',
    '保留人工备注: reviewer''s decision', '2026-12-05T00:00:00Z'::timestamptz,
    jsonb_build_object('input_hash', u.input_hash, 'rule_version', 'test')
FROM units u CROSS JOIN staging_test_work w
WHERE u.source_key = {{json}}->>'test_changed_source_key';
CREATE TEMP TABLE staging_test_review ON COMMIT DROP AS SELECT * FROM reviews
WHERE unit_key IN (SELECT unit_key FROM units WHERE source_key = {{json}}->>'test_changed_source_key');
`;
  await runRollback("snapshot", `${CAPTURE_BEFORE}${setup}${LOAD_SQL}
DO $test$
BEGIN
  IF (SELECT COUNT(*) FROM units) <> 3389 OR
     (SELECT COUNT(*) FROM units WHERE is_active) <> 3388 OR
     (SELECT is_active FROM units WHERE source_key = {{json}}->>'test_removed_source_key') THEN
    RAISE EXCEPTION 'Missing row was not deactivated exactly once';
  END IF;
  IF EXISTS (SELECT FROM staging_test_before b JOIN units u USING (source_key)
      WHERE b.unit_key <> u.unit_key) THEN RAISE EXCEPTION 'Identity changed'; END IF;
  IF (SELECT COUNT(*) FROM staging_changed) <> 1 OR
     (SELECT COUNT(*) FROM reviews r JOIN staging_test_review b USING (unit_key)
      WHERE r.review_status = 'stale' AND (to_jsonb(r) - 'review_status') =
        (to_jsonb(b) - 'review_status')) <> 1 THEN
    RAISE EXCEPTION 'Stale review lost a manual decision';
  END IF;
END $test$;
SELECT json_build_object('total', (SELECT COUNT(*) FROM units),
  'active', (SELECT COUNT(*) FROM units WHERE is_active), 'missing_inactive', TRUE,
  'review_status', r.review_status, 'work_key_preserved', r.work_key = b.work_key,
  'decision_source', r.decision_source, 'review_note', r.review_note,
  'all_other_review_fields_preserved', (to_jsonb(r) - 'review_status') = (to_jsonb(b) - 'review_status'))
FROM reviews r JOIN staging_test_review b USING (unit_key);
`, batch, initial);

  // An empty scoped full snapshot must affect only that mount, even when other mounts exist.
  const scope = "/Cloudflare/2026";
  const scoped = prepareBatch([], { fullSnapshot: true, mountScope: scope, snapshotId: "test-empty-mount" });
  await runRollback("snapshot-mount-isolation", `${CAPTURE_BEFORE}${LOAD_SQL}
DO $test$
BEGIN
  IF EXISTS (SELECT FROM units WHERE starts_with(source_key, 'openlist:/Cloudflare/2026/') AND is_active) OR
     EXISTS (SELECT FROM units u JOIN staging_test_before b USING (unit_key)
       WHERE NOT starts_with(u.source_key, 'openlist:/Cloudflare/2026/') AND to_jsonb(u) <> to_jsonb(b)) THEN
    RAISE EXCEPTION 'Full snapshot crossed mount boundary';
  END IF;
END $test$;
SELECT json_build_object('empty_mount_deactivated', COUNT(*) FILTER (WHERE NOT is_active),
  'other_mount_active', COUNT(*) FILTER (WHERE is_active), 'mount_boundary_preserved', TRUE) FROM units;
`, scoped, initial);
}

try {
  const { values } = parseArgs({ strict: true, options: { case: { type: "string", default: "all" } } });
  const cases = { reordered, partial, snapshot };
  if (values.case !== "all" && !Object.hasOwn(cases, values.case)) throw new Error("case must be all, reordered, partial or snapshot");
  // Reuse the persisted input snapshot so every worktree can run the rollback
  // checks without a private data file or a clean review/cache database.
  const records = await readOnlyRows("SELECT parsed FROM units ORDER BY source_key");
  const parsed = records.map(row => row.parsed);
  assert.equal(records.length, 3389);
  const status = (await readOnlyRows(`SELECT COUNT(*) AS total, COUNT(*) FILTER (WHERE is_active) AS active,
    COUNT(*) FILTER (WHERE last_seen_snapshot = '2026-12-05-initial') AS initial FROM units`))[0];
  assert.deepEqual(status, { total: 3389, active: 3389, initial: 3389 });
  const initial = await fingerprint();
  for (const [name, run] of Object.entries(cases)) {
    if (values.case === "all" || values.case === name) await run(parsed, initial);
  }
  console.log(JSON.stringify({ result: "PASS", final: status, table_fingerprints: initial }, null, 2));
} catch (error) {
  console.error(`Idempotency regression failed: ${error.stack}`);
  process.exitCode = 1;
}
