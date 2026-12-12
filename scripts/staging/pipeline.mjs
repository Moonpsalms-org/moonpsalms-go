import { createHash, randomUUID } from "node:crypto";
import { readFile, mkdir, open, link, unlink, readFile as readBytes } from "node:fs/promises";
import path from "node:path";
import { pathToFileURL } from "node:url";
import { parseArgs } from "node:util";
import { queryJsonLines } from "./db.mjs";

export const RULE_VERSION = "staging-rank-v2";
export const ADAPTER_VERSION = "staging-api-v1";
export const NON_WORK_ROLES = new Set(["missing_notice", "ignore", "doc", "save"]);
export const SUCCESS = new Set(["ok", "empty"]);
export const canonical = value => {
  if (Array.isArray(value)) return `[${value.map(canonical).join(",")}]`;
  if (value && typeof value === "object") return `{${Object.keys(value).sort().map(k => `${JSON.stringify(k)}:${canonical(value[k])}`).join(",")}}`;
  return JSON.stringify(value);
};
export const hash = value => createHash("sha256").update(canonical(value)).digest("hex");
export const normalizeTitle = value => (value ?? "").normalize("NFKC").toLowerCase().replace(/[^\p{L}\p{N}]/gu, "");
export const sleep = ms => new Promise(resolve => setTimeout(resolve, ms));
export const direct = url => process.argv[1] && url === pathToFileURL(path.resolve(process.argv[1])).href;

export function options(args = process.argv.slice(2), extra = {}) {
  const { values } = parseArgs({ args, strict: true, options: {
    sample: { type: "string" }, all: { type: "boolean", default: false },
    refresh: { type: "boolean", default: false }, verbose: { type: "boolean", default: false }, ...extra,
  } });
  if (values.all && values.sample) throw new Error("--sample and --all are mutually exclusive");
  return { ...values, sample: values.all ? null : values.sample ?? "data/staging_sample_units.json" };
}

export async function targetSpec(opts) {
  if (opts.all) return { all: true, source_keys: [] };
  const samples = JSON.parse(await readFile(opts.sample, "utf8"));
  if (!Array.isArray(samples) || samples.length === 0) throw new Error("Sample must be a nonempty JSON array");
  const keys = samples.map(row => row.source_key);
  if (keys.some(key => typeof key !== "string" || !key.startsWith("openlist:")) || new Set(keys).size !== keys.length) {
    throw new Error("Sample needs unique OpenList source_keys");
  }
  return { all: false, source_keys: keys };
}

const TARGET_UNITS = `SELECT unit_key FROM units WHERE ({{json}}->>'all')::boolean OR
  source_key IN (SELECT jsonb_array_elements_text({{json}}->'source_keys'))`;
const TARGET_WORKS = `SELECT work_key FROM reviews WHERE unit_key IN (${TARGET_UNITS})`;
const CACHE_COLUMNS = `cache_id, source, kind, request_key, http_status, result_status,
  response_hash, request, meta, fetched_at`;

export function snapshotSql({ includeReviews = true, includeWorks = true, includeCache = true,
  includeCacheResponse = true, cacheKinds = null } = {}) {
  let sql = `SELECT jsonb_build_object('t', 'units', 'row', to_jsonb(u)) FROM units u
    WHERE unit_key IN (${TARGET_UNITS}) ORDER BY source_key;\n`;
  if (includeReviews) sql += `SELECT jsonb_build_object('t', 'reviews', 'row', to_jsonb(r)) FROM reviews r
    WHERE unit_key IN (${TARGET_UNITS}) OR (decision_source = 'human' AND work_key IN (${TARGET_WORKS}))
    ORDER BY unit_key;\n`;
  // Other identities are needed to detect redirects or existing cross-work bindings.
  if (includeWorks) sql += `SELECT jsonb_build_object('t', 'works', 'row', to_jsonb(w)) FROM work_registry w ORDER BY work_key;\n`;
  if (includeCache) {
    if (cacheKinds && (!Array.isArray(cacheKinds) || cacheKinds.some(kind => !["search", "batch_refs", "detail"].includes(kind)))) {
      throw new Error("Invalid cacheKinds");
    }
    const kindFilter = cacheKinds ? `AND c.kind IN (${cacheKinds.map(kind => `'${kind}'`).join(",") || "NULL"})` : "";
    sql += `SELECT jsonb_build_object('t', 'cache', 'row', to_jsonb(c))
    FROM (SELECT ${CACHE_COLUMNS}${includeCacheResponse ? ", response" : ""} FROM api_cache) c
    WHERE (({{json}}->>'all')::boolean
      OR (c.meta->'unit_source_keys') ?| ARRAY(SELECT jsonb_array_elements_text({{json}}->'source_keys'))
      OR c.cache_id IN (SELECT (ref->>'cache_id')::bigint FROM reviews r,
        jsonb_array_elements(r.review_basis->'cache_refs') ref WHERE r.unit_key IN (${TARGET_UNITS}))
      OR c.cache_id IN (SELECT (ref->>'cache_id')::bigint FROM work_registry w,
        jsonb_array_elements(w.selected_evidence->'cache_refs') ref WHERE w.work_key IN (${TARGET_WORKS})))
      ${kindFilter} ORDER BY c.cache_id;\n`;
  }
  return sql;
}

export const SNAPSHOT_SQL = snapshotSql();

export async function readSnapshot(spec, { sql = SNAPSHOT_SQL, readOnly = true, rollback = false } = {}) {
  const data = { units: [], reviews: [], works: [], cache: [] };
  await queryJsonLines(sql, ({ t, row }) => {
    if (!Object.hasOwn(data, t) || !row) throw new Error("Invalid snapshot row");
    data[t].push(row);
  }, { jsonData: spec, readOnly, rollback });
  if (!spec.all && data.units.length !== spec.source_keys.length) throw new Error("Some sample source_keys are missing from units");
  return data;
}

export async function snapshot(opts, projection = {}) {
  return readSnapshot(await targetSpec(opts), { sql: snapshotSql(projection) });
}

export function progressReporter(stage, total, metrics, { log = console.log, every = 50 } = {}) {
  const started = Date.now();
  return done => {
    if (done !== total && done % every !== 0) return;
    log(JSON.stringify({ stage, done, total, network_requests: metrics.network_requests,
      cache_hits: metrics.cache_hits, failures: metrics.failures,
      elapsed_sec: Number(((Date.now() - started) / 1000).toFixed(1)) }));
  };
}

export function queryTitles(parsed) {
  const titles = [parsed.title_ja, parsed.title_primary, parsed.title_zh, parsed.title_en, ...(parsed.alt_titles ?? [])];
  const result = [];
  for (const title of titles.filter(Boolean)) {
    const cleaned = title.normalize("NFKC").replace(/\s+/g, " ").trim();
    result.push(cleaned);
    if (/[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]\s+[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]/u.test(cleaned)) result.push(cleaned.replace(/\s+/g, ""));
    if (/[a-z][A-Z]/.test(cleaned)) result.push(cleaned.replace(/([a-z])([A-Z])/g, "$1 $2"));
  }
  // Recover sequel numbers from package names when the Chinese parsed name omits them.
  const packageStem = (parsed.files?.[0]?.name ?? "").replace(/(?:[._-]part\d+)?\.(rar|zip|7z)$/i, "");
  const number = packageStem.match(/(?:\s|[a-z])([2-9])$/i)?.[1];
  if (number && !/\d$/.test(parsed.title_primary ?? "")) result.unshift(`${parsed.title_primary}${number}`);
  return [...new Set(result.filter(Boolean))];
}

export function vndbId(parsed) {
  return [parsed.filename_vndb_id, parsed.vndb_id].find(id => /^v\d+$/i.test(id ?? ""))?.toLowerCase() ?? null;
}

export function refsFor(item, source = "nextmoe") {
  const refs = source === "nextmoe" ? [
    { source: "nextmoe", external_id: String(item.id), entity_kind: "work" },
    ...(item.refs ?? []).map(ref => ({ source: ref.source, external_id: String(ref.external_id) })),
  ] : [{ source, external_id: String(item.id) }];
  return normalizeRefs(refs);
}

const PUBLIC_REF_SOURCES = new Set(["nextmoe", "vndb", "bangumi", "erogamescape", "howlongtobeat", "steam", "dlsite", "dmm", "getchu"]);

// Apply the same contract to newly collected and historical in-memory references.
export function normalizeRefs(refs) {
  return uniqueRefs(refs.filter(ref => PUBLIC_REF_SOURCES.has(ref.source))
    .map(ref => ({ ...ref, entity_kind: refEntityKind(ref) })));
}

export function refEntityKind(ref) {
  return ["nextmoe", "bangumi", "erogamescape", "howlongtobeat"].includes(ref.source) ||
    (ref.source === "vndb" && /^v\d+$/i.test(ref.external_id)) ? "work" : "release";
}

export function uniqueRefs(refs) {
  return [...new Map(refs.map(ref => [canonical(ref), ref])).values()].sort((a, b) => canonical(a).localeCompare(canonical(b)));
}

export function nextTitles(item) {
  const titles = [item.display_name, item.latin, ...Object.values(item.localized ?? {}).filter(x => !x.is_machine).map(x => x.value),
    ...(item.titles ?? []).filter(x => !x.is_machine).map(x => x.value ?? x.title)].filter(Boolean);
  const variants = titles.flatMap(title => {
    const out = [title.replace(/\s*(?:完全版|豪華限定版|豪华限定版)\s*$/u, "")];
    // Bilingual catalog labels can concatenate a Chinese title and its Latin series name.
    if (/[\p{Script=Han}]/u.test(title) && /[A-Za-z]/.test(title) && !/[\p{Script=Hiragana}\p{Script=Katakana}]/u.test(title)) {
      const chinese = title.replace(/[A-Za-z][A-Za-z\s'’!-]*/g, "").trim();
      if ((chinese.match(/\p{Script=Han}/gu) ?? []).length >= 2) out.push(chinese);
      out.push(...title.split(/\s+[～~]\s+/).filter(part => normalizeTitle(part).length >= 4));
    }
    return out;
  });
  return [...new Set([...titles, ...variants].filter(Boolean))];
}

export function itemsOf(cache) {
  if (!SUCCESS.has(cache.result_status)) return [];
  if (cache.source === "nextmoe") return cache.kind === "detail" ? [cache.response] : cache.response.items ?? [];
  if (cache.source === "vndb") return cache.response.results ?? [];
  return cache.kind === "detail" ? [cache.response] : cache.response.data ?? [];
}

export async function writeImmutable(file, bytes) {
  await mkdir(path.dirname(file), { recursive: true });
  const temporary = path.join(path.dirname(file), `.${path.basename(file)}.${randomUUID()}.tmp`);
  const handle = await open(temporary, "wx");
  try {
    await handle.writeFile(bytes); await handle.sync(); await handle.close();
    try { await link(temporary, file); }
    catch (error) {
      if (error.code !== "EEXIST") throw error;
      if ((await readBytes(file)).equals(Buffer.from(bytes))) return "identical-existing-file";
      throw new Error(`Immutable output already exists with different content: ${file}`);
    }
    return "created";
  } finally {
    await handle.close().catch(() => {});
    await unlink(temporary);
  }
}
