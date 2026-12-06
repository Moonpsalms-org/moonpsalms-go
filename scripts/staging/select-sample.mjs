#!/usr/bin/env node
import assert from "node:assert/strict";
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { queryJson, execWithJsonStdin } from "./db.mjs";
import { readUnits, sourceKey } from "./load-units.mjs";

// Snapshot labels identify the historical baseline; all database selections use source_key.
const BASELINE_IDS = [
  "U0001", "U0006", "U0011", "U0008", "U0010", "U0048", "U0457", "U0484", "U0497",
  "U0737", "U0748", "U0239", "U0508", "U0630", "U0631", "U0330", "U0332", "U0334",
  "U0337", "U0359", "U0512", "U0594", "U0975", "U0802", "U1771",
];

function counts(rows, getValue) {
  const tally = new Map();
  for (const row of rows) {
    const key = getValue(row);
    tally.set(key, (tally.get(key) ?? 0) + 1);
  }
  return Object.fromEntries([...tally].sort(([a], [b]) => a.localeCompare(b)));
}

try {
  const source = await readUnits();
  const inputById = new Map(source.map(row => [row.unit_id, row]));
  const baselineKeys = BASELINE_IDS.map(id => {
    assert.ok(inputById.has(id), `Missing baseline record ${id}`);
    return sourceKey(inputById.get(id));
  });
  const available = await queryJson(`SELECT source_key, naming_rule_id, resource_role,
    (parsed->>'is_multipart')::boolean AS is_multipart, parsed->>'dir' AS dir,
    jsonb_array_length(parsed->'files') AS part_count FROM units WHERE is_active ORDER BY source_key`);
  const byKey = new Map(available.map(row => [row.source_key, row]));
  const selected = new Map();
  for (const key of baselineKeys) {
    assert.ok(byKey.has(key), `Baseline source_key is not active: ${key}`);
    selected.set(key, { source_key: key, baseline_sample: true, sample_reason: "historical 25-sample baseline" });
  }
  function addWhere(predicate, reason, all = false) {
    const candidates = available.filter(row => !selected.has(row.source_key) && predicate(row));
    assert.ok(candidates.length, `No sample available for ${reason}`);
    for (const row of all ? candidates : candidates.slice(0, 1)) {
      selected.set(row.source_key, { source_key: row.source_key, baseline_sample: false, sample_reason: reason });
    }
  }
  addWhere(row => row.is_multipart, "multipart archive family and volume order", true);
  for (const role of ["dlc", "patch", "ost", "artbook_extra", "missing_notice", "save", "ignore", "doc"]) {
    addWhere(row => row.resource_role === role, `${role} role`);
  }
  addWhere(row => row.dir.startsWith("/Cloudflare/2026/"), "Cloudflare annual mount");
  assert.equal(selected.size, 40, "Representative selection must contain exactly 40 source_keys");
  const sql = `SELECT COALESCE(jsonb_agg(to_jsonb(u) || jsonb_build_object(
      'baseline_sample', (s.value->>'baseline_sample')::boolean,
      'sample_reason', s.value->>'sample_reason') ORDER BY s.ordinality), '[]'::jsonb)
    FROM jsonb_array_elements({{json}}) WITH ORDINALITY s(value, ordinality)
    JOIN units u ON u.source_key = s.value->>'source_key' WHERE u.is_active;`;
  const samples = JSON.parse(await execWithJsonStdin(sql, [...selected.values()]));
  assert.equal(samples.length, 40);
  assert.equal(new Set(samples.map(row => row.source_key)).size, 40);
  assert.equal(samples.filter(row => row.baseline_sample).length, 25);
  assert.ok(baselineKeys.every(key => samples.some(row => row.source_key === key)));
  assert.equal(new Set(samples.map(row => row.naming_rule_id)).size, 8);
  for (const role of ["dlc", "patch", "ost", "artbook_extra"]) assert.ok(samples.some(row => row.resource_role === role));
  const output = fileURLToPath(new URL("../../data/staging_sample_units.json", import.meta.url));
  await mkdir(path.dirname(output), { recursive: true });
  await writeFile(output, `${JSON.stringify(samples, null, 2)}\n`, "utf8");
  console.log(JSON.stringify({ output: path.relative(process.cwd(), output), count: samples.length,
    baseline_count: 25, supplemental_count: 15,
    naming_rule_id: counts(samples, row => row.naming_rule_id),
    resource_role: counts(samples, row => row.resource_role),
    multipart: counts(samples, row => String(row.parsed.is_multipart)),
    snapshot_ids: counts(samples, row => row.last_seen_snapshot),
    sample_ids: samples.map(row => row.parsed.unit_id),
  }, null, 2));
} catch (error) {
  console.error(`Sample selection failed: ${error.stack}`);
  process.exitCode = 1;
}
