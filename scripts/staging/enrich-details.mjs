#!/usr/bin/env node
import { execWithJsonStdin } from "./db.mjs";
import { createClient, hasBangumiAuth, scrub } from "./api.mjs";
import { options, snapshot, SUCCESS, refsFor, uniqueRefs, direct, progressReporter } from "./pipeline.mjs";

export function mergedTarget(response) {
  if (response?.code !== "ENTITY_MERGED" && response?.error?.code !== "ENTITY_MERGED") return null;
  const candidates = [response.new_id, response.target_id, response.merged_into, response.redirect_to,
    response.canonical_id, response.details?.new_id, response.details?.target_id,
    response.error?.details?.new_id, response.error?.details?.target_id];
  for (const candidate of candidates) {
    const value = typeof candidate === "object" ? candidate?.id ?? candidate?.work_id : candidate;
    if (/^\d+$/.test(String(value ?? ""))) return String(value);
    const match = String(value ?? "").match(/^\/?v2\/catalog\/works\/(\d+)$/);
    if (match) return match[1];
  }
  throw new Error("ENTITY_MERGED response lacks a recognized official target ID");
}

export function assertRedirect(work, target, works, reviews) {
  const conflict = works.find(w => w.work_key !== work.work_key &&
    (w.primary_ref === `nextmoe:${target}` || w.selected_refs.some(r => r.source === "nextmoe" && r.entity_kind === "work" && r.external_id === target)));
  if (conflict || reviews.some(r => r.work_key === work.work_key && r.decision_source === "human")) {
    const error = new Error(`Official merge needs human resolution: nextmoe:${target} is bound or manually locked`);
    error.code = "MERGE_CONFLICT";
    throw error;
  }
}

export const ENRICH_WRITE_SQL = `
LOCK TABLE work_registry, reviews IN SHARE ROW EXCLUSIVE MODE;
DO $guard$
BEGIN
  IF EXISTS (SELECT FROM jsonb_array_elements({{json}}->'works') i
    JOIN work_registry w ON w.work_key = (i->>'work_key')::uuid
    JOIN reviews r ON r.work_key = w.work_key
    WHERE r.decision_source = 'human' AND w.primary_ref IS DISTINCT FROM i->>'primary_ref') THEN
    RAISE EXCEPTION 'NextMoe official redirect identity is manually locked';
  END IF;
  IF EXISTS (SELECT FROM jsonb_array_elements({{json}}->'works') incoming
    JOIN work_registry other ON other.work_key <> (incoming->>'work_key')::uuid
    WHERE EXISTS (SELECT FROM jsonb_array_elements(incoming->'selected_refs') ref
      WHERE ref->>'source' = 'nextmoe' AND ref->>'entity_kind' = 'work'
      AND (other.primary_ref = 'nextmoe:' || (ref->>'external_id') OR
        other.selected_refs @> jsonb_build_array(ref)))) THEN
    RAISE EXCEPTION 'NextMoe official redirect identity is bound to another work';
  END IF;
END $guard$;
UPDATE work_registry w SET selected_refs = i->'selected_refs',
  primary_ref = i->>'primary_ref', selected_evidence = i->'selected_evidence', updated_at = NOW()
FROM jsonb_array_elements({{json}}->'works') i WHERE w.work_key = (i->>'work_key')::uuid;
UPDATE reviews r SET review_basis = r.review_basis || jsonb_build_object('cache_refs', i->'cache_refs')
FROM jsonb_array_elements({{json}}->'reviews') i WHERE r.unit_key = (i->>'unit_key')::uuid
  AND r.decision_source = 'rule' AND r.review_status = 'auto_approved';
SELECT jsonb_build_object('enriched_works', jsonb_array_length({{json}}->'works'),
  'updated_rule_reviews', jsonb_array_length({{json}}->'reviews'));
`;

async function enrichWork(original, { client, registry, allReviews, workReviews, sourceKeys, bangumiAuth }) {
  const work = structuredClone(original);
  const nextRef = work.selected_refs.find(r => r.source === "nextmoe" && r.entity_kind === "work" && `nextmoe:${r.external_id}` === work.primary_ref) ??
    work.selected_refs.find(r => r.source === "nextmoe" && r.entity_kind === "work");
  const details = [];
  let next = null;
  if (nextRef) {
    let currentId = nextRef.external_id;
    const visited = new Set();
    for (let hop = 0; hop < 5; hop++) {
      if (visited.has(currentId)) throw new Error("Official merge redirect cycle");
      visited.add(currentId);
      const cache = await client.request("nextmoe", "detail", `/v2/catalog/works/${currentId}`, {
        params: { nsfw: true, view: "full", include: "screenshots,platforms" }, sourceKeys,
      });
      const target = cache.http_status === 404 ? mergedTarget(cache.response) : null;
      if (target) {
        assertRedirect(work, target, registry, allReviews);
        const redirect = { code: "ENTITY_MERGED", from_id: currentId, to_id: target };
        await execWithJsonStdin(`UPDATE api_cache SET meta = meta || jsonb_build_object('redirect', {{json}}->'redirect')
          WHERE cache_id = ({{json}}->>'cache_id')::bigint;`, { cache_id: cache.cache_id, redirect });
        work.selected_evidence.redirects = [...(work.selected_evidence.redirects ?? []), redirect];
        work.primary_ref = `nextmoe:${target}`;
        currentId = target;
        continue;
      }
      if (!SUCCESS.has(cache.result_status) || !cache.response?.id || String(cache.response.id) !== currentId) {
        throw new Error(`NextMoe detail unavailable for selected work ${currentId}: HTTP ${cache.http_status}, ${cache.result_status}`);
      }
      next = cache.response;
      details.push(cache);
      work.selected_refs = uniqueRefs([...work.selected_refs, ...refsFor(next)]);
      break;
    }
    if (!next) throw new Error("Official merge redirect chain exceeded five hops");
  }
  const chinese = next?.intros?.find(intro => intro.lang === "zh-Hans");
  const bangumi = work.selected_refs.find(r => r.source === "bangumi" && r.entity_kind === "work");
  if (bangumi && bangumiAuth && (!chinese || chinese.is_machine === true)) {
    const cache = await client.request("bangumi", "detail", `/v0/subjects/${bangumi.external_id}`, { sourceKeys });
    if (SUCCESS.has(cache.result_status)) details.push(cache);
  }
  const extra = details.map(c => ({ cache_id: c.cache_id, response_hash: c.response_hash }));
  const merge = refs => [...new Map([...refs, ...extra].map(ref => [ref.cache_id, ref])).values()].sort((a, b) => a.cache_id - b.cache_id);
  work.selected_evidence.cache_refs = merge(work.selected_evidence.cache_refs ?? []);
  work.selected_evidence.detail_cache_ids = details.map(c => c.cache_id);
  const reviews = workReviews.filter(r => r.decision_source === "rule" && r.review_status === "auto_approved")
    .map(review => ({ unit_key: review.unit_key, cache_refs: merge(review.review_basis.cache_refs ?? []) }));
  return { work, reviews, nextmoe_id: nextRef?.external_id ?? null };
}

const mergeConflict = error => error.code === "MERGE_CONFLICT" ||
  /NextMoe official redirect identity|duplicate key value violates unique constraint "work_registry_primary_ref_key"/.test(error.message);

export async function enrichDetails(opts, { data: suppliedData, client: suppliedClient,
  commit = payload => execWithJsonStdin(ENRICH_WRITE_SQL, payload), log = console.log, bangumiAuth = hasBangumiAuth } = {}) {
  const batchSize = Number(opts["batch-size"] ?? 100);
  if (!Number.isSafeInteger(batchSize) || batchSize < 1) throw new Error("--batch-size must be a positive integer");
  const started = Date.now();
  const data = suppliedData ?? await snapshot(opts, { includeCache: false });
  const targets = new Set(data.units.map(u => u.unit_key));
  const selected = data.reviews.filter(r => targets.has(r.unit_key) && r.work_key);
  const workKeys = new Set(selected.map(r => r.work_key));
  const client = suppliedClient ?? await createClient(opts);
  const workList = data.works.filter(w => workKeys.has(w.work_key));
  const registry = [...data.works];
  const registryIndex = new Map(registry.map((work, index) => [work.work_key, index]));
  const reviewsByWork = new Map();
  for (const review of selected) {
    const list = reviewsByWork.get(review.work_key) ?? [];
    list.push(review); reviewsByWork.set(review.work_key, list);
  }
  const sourceByUnit = new Map(data.units.map(unit => [unit.unit_key, unit.source_key]));
  const summary = { enriched_works: 0, failed_works: [], conflict_works: [], committed_batches: 0, metrics: client.metrics };
  const progress = progressReporter("enrich", workList.length, client.metrics, { log });
  let pending = [];
  const failed = (error, work, nextId) => ({ work_key: work.work_key, nextmoe_id: nextId, reason: scrub(error.message) });
  const committed = entries => {
    summary.enriched_works += entries.length; summary.committed_batches++;
    for (const entry of entries) registry[registryIndex.get(entry.work.work_key)] = entry.work;
  };
  const payload = entries => ({ works: entries.map(entry => entry.work), reviews: entries.flatMap(entry => entry.reviews) });
  async function flush() {
    if (!pending.length) return;
    const entries = pending; pending = [];
    try { await commit(payload(entries)); committed(entries); }
    catch (error) {
      if (!mergeConflict(error)) throw error;
      // Isolate a late binding conflict so one rejected work does not roll back its peers.
      for (const entry of entries) {
        try { await commit(payload([entry])); committed([entry]); }
        catch (singleError) {
          if (!mergeConflict(singleError)) throw singleError;
          summary.conflict_works.push(failed(singleError, entry.work, entry.nextmoe_id));
        }
      }
    }
  }
  let done = 0;
  for (const original of workList) {
    const workReviews = reviewsByWork.get(original.work_key);
    const sourceKeys = workReviews.map(review => sourceByUnit.get(review.unit_key));
    const nextId = original.primary_ref?.startsWith("nextmoe:") ? original.primary_ref.slice(8) :
      original.selected_refs.find(ref => ref.source === "nextmoe" && ref.entity_kind === "work")?.external_id ?? null;
    try {
      pending.push(await enrichWork(original, { client, registry, allReviews: data.reviews, workReviews, sourceKeys, bangumiAuth }));
    } catch (error) {
      const list = mergeConflict(error) ? summary.conflict_works : summary.failed_works;
      list.push(failed(error, original, nextId));
    }
    done++;
    if (done % batchSize === 0) await flush();
    if (done < workList.length) progress(done);
  }
  await flush();
  progress(done);
  summary.elapsed_sec = Number(((Date.now() - started) / 1000).toFixed(1));
  summary.exit_code = summary.failed_works.length || summary.conflict_works.length ? 1 : 0;
  log(JSON.stringify(summary));
  return summary;
}

if (direct(import.meta.url)) enrichDetails(options(process.argv.slice(2), { "batch-size": { type: "string", default: "100" } }))
  .then(summary => { process.exitCode = summary.exit_code; })
  .catch(error => { console.error(error.message); process.exitCode = 1; });
