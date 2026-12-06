#!/usr/bin/env node
import { randomUUID } from "node:crypto";
import { execWithJsonStdin } from "./db.mjs";
import { options, snapshot, NON_WORK_ROLES, queryTitles, vndbId, normalizeTitle, nextTitles,
  refsFor, refEntityKind, itemsOf, hash, RULE_VERSION, uniqueRefs, direct } from "./pipeline.mjs";

function similarity(a, b) {
  a = normalizeTitle(a); b = normalizeTitle(b);
  if (!a || !b) return 0;
  if (a === b) return 1;
  const grams = text => { const out = new Map(); for (let i = 0; i < text.length - 1; i++) out.set(text.slice(i, i + 2), (out.get(text.slice(i, i + 2)) ?? 0) + 1); return out; };
  const left = grams(a), right = grams(b);
  let overlap = 0;
  for (const [gram, count] of left) overlap += Math.min(count, right.get(gram) ?? 0);
  return 2 * overlap / Math.max(1, a.length + b.length - 2);
}

export function markers(titles) {
  const joined = titles.filter(Boolean).join(" ").normalize("NFKC").toLowerCase()
    .replace(/\br[\s-]*18\b|18(?=\s*禁)/g, " ");
  const decimals = new Set([...joined.matchAll(/(?:^|[^\d.])(\d+\.\d+)(?=$|[^\d.])/g)].map(match => match[1]));
  const numbers = new Set(decimals);
  for (const match of joined.matchAll(/(?:^|[^\d.])([2-9]|[1-9]\d)(?=$|[^\d.])/g)) {
    const end = match.index + match[0].length;
    if (!/^d/i.test(joined.slice(end))) numbers.add(match[1]);
  }
  const roman = { ii: "2", iii: "3", iv: "4", v: "5", vi: "6", vii: "7", viii: "8", ix: "9", x: "10", xi: "11", xii: "12" };
  for (const match of joined.matchAll(/\b(xii|viii|vii|iii|xi|ix|iv|vi|ii|x|v)\b/g)) numbers.add(roman[match[1]]);
  // A chapter label is more specific than a bare series number in another alias.
  for (const decimal of decimals) numbers.delete(decimal.split(".")[0]);
  return { numbers, decimals, suffixes: [
    [/after|アフター/i, "after"], [/append|アペンド/i, "append"], [/外伝|外传/, "gaiden"],
    [/\bif\b/i, "if"], [/\bfd\b|ファンディスク/i, "fd"],
  ].filter(([regex]) => regex.test(joined)).map(([, label]) => label) };
}

export function rankCandidates(unit, cacheRows) {
  const titles = queryTitles(unit.parsed);
  const expected = markers(titles);
  const knownId = vndbId(unit.parsed);
  const found = new Map();
  for (const cache of cacheRows) {
    if (cache.kind === "detail" || !cache.meta?.unit_source_keys?.includes(unit.source_key)) continue;
    itemsOf(cache).forEach((item, index) => {
      const candidateTitles = cache.source === "nextmoe" ? nextTitles(item) : cache.source === "vndb" ?
        [item.title, item.alttitle, ...(item.titles ?? []).map(t => t.title)] : [item.name, item.name_cn];
      const refs = refsFor(item, cache.source);
      const agreement = Math.max(0, ...titles.flatMap(a => candidateTitles.map(b => similarity(a, b))));
      const signature = markers(candidateTitles);
      const numberConflict = [...expected.numbers].some(n => !signature.numbers.has(n)) ||
        [...signature.decimals].some(n => !expected.decimals.has(n));
      const suffixConflict = expected.suffixes.some(suffix => !signature.suffixes.includes(suffix));
      const refMatch = knownId && refs.some(ref => ref.source === "vndb" && ref.entity_kind === "work" && ref.external_id === knownId);
      const companies = cache.source === "nextmoe" ? (item.companies ?? []).flatMap(c => [c.display_name, ...Object.values(c.localized ?? {}).map(x => x.value)]) :
        cache.source === "vndb" ? (item.developers ?? []).flatMap(c => [c.name, c.original]) : [];
      const brand = unit.parsed.brand_raw && companies.some(c => similarity(c, unit.parsed.brand_raw) > .9);
      const date = item.release_date ?? item.released ?? item.date;
      const dateMatch = unit.parsed.release_date && date === unit.parsed.release_date;
      const vref = refs.some(r => r.source === "vndb" && r.entity_kind === "work");
      const completeness = !numberConflict && !suffixConflict ? Math.min(14, new Set(refs.map(r => r.source)).size * 1.8) + (vref ? 5 : 0) + (date ? 3 : 0) + (companies.length ? 3 : 0) : 0;
      const score = Math.round(agreement * 100 + (cache.source === "nextmoe" ? 8 : 0) + completeness +
        (refMatch ? 35 : knownId ? -120 : 0) + (brand ? 8 : 0) + (dateMatch ? 6 : 0) -
        (numberConflict ? 95 : 0) - (suffixConflict ? 80 : 0));
      const candidate = { source: cache.source, external_id: String(item.id), cache_id: cache.cache_id,
        response_hash: cache.response_hash, rank_raw: index + 1, score, title_similarity: agreement,
        refs, title: candidateTitles[0] ?? "", number_conflict: numberConflict, suffix_conflict: suffixConflict,
        reasons: [`title_similarity=${agreement.toFixed(4)}`, `complete=${completeness.toFixed(1)}`,
          ...(refMatch ? ["known_vndb_ref"] : []), ...(brand ? ["brand_match"] : []), ...(dateMatch ? ["release_date_match"] : []),
          ...(numberConflict ? ["sequel_number_conflict"] : []), ...(suffixConflict ? ["fd_or_side_story_conflict"] : [])] };
      const key = `${cache.source}:${item.id}`;
      if (!found.has(key) || found.get(key).score < score) found.set(key, candidate);
    });
  }
  return [...found.values()].sort((a, b) => b.score - a.score || a.source.localeCompare(b.source) || a.external_id.localeCompare(b.external_id));
}

function identityIds(refs, source) {
  return new Set(refs.filter(ref => ref.source === source && refEntityKind(ref) === "work").map(ref => ref.external_id));
}

export function compatibleWorkRefs(left, right) {
  for (const source of ["nextmoe", "vndb"]) {
    const a = identityIds(left, source), b = identityIds(right, source);
    if (a.size > 1 || b.size > 1 || (a.size && b.size && [...a].some(id => !b.has(id)))) return false;
  }
  return true;
}

function sameIdentity(a, b) {
  return compatibleWorkRefs(a.refs, b.refs) && a.refs.some(ref => refEntityKind(ref) === "work" &&
    b.refs.some(other => other.source === ref.source && refEntityKind(other) === "work" && other.external_id === ref.external_id));
}

export function planReviews(data) {
  const existingReviews = new Map(data.reviews.map(r => [r.unit_key, r]));
  const humanWorks = new Set(data.reviews.filter(review => review.decision_source === "human").map(review => review.work_key));
  const works = new Map(data.works.map(original => {
    const work = structuredClone(original);
    if (!humanWorks.has(work.work_key)) {
      work.selected_refs = uniqueRefs(work.selected_refs.map(ref => ({ ...ref, entity_kind: refEntityKind(ref) })));
      const dirtyIdentity = !compatibleWorkRefs(work.selected_refs, work.selected_refs);
      if (dirtyIdentity) {
        const separator = work.primary_ref?.indexOf(":") ?? -1;
        work.selected_refs = separator < 0 ? [] : [{ source: work.primary_ref.slice(0, separator),
          external_id: work.primary_ref.slice(separator + 1), entity_kind: "work" }];
        work.selected_evidence = { ...work.selected_evidence, cache_refs: [], detail_cache_ids: [] };
      } else {
        const detailIds = new Set(work.selected_evidence.detail_cache_ids ?? []);
        work.selected_evidence.cache_refs = (work.selected_evidence.cache_refs ?? []).filter(ref => detailIds.has(ref.cache_id));
      }
    }
    return [work.primary_ref, work];
  }));
  const decisions = [];
  const registry = [];
  const sorted = [...data.units].filter(u => u.is_active).sort((a, b) =>
    Number(a.resource_role !== "main") - Number(b.resource_role !== "main") || a.source_key.localeCompare(b.source_key));
  for (const unit of sorted) {
    if (existingReviews.get(unit.unit_key)?.decision_source === "human") continue;
    const candidates = rankCandidates(unit, data.cache);
    const best = candidates[0];
    const distinctRunnerUp = candidates.find(c => best && !sameIdentity(best, c));
    const sufficientMargin = !distinctRunnerUp || best.score - distinctRunnerUp.score >= 6;
    const consistentIdentity = best && compatibleWorkRefs(best.refs, best.refs);
    const high = best && consistentIdentity && best.score >= 110 && best.title_similarity >= .87 && !best.number_conflict && !best.suffix_conflict && sufficientMargin;
    const short = Math.min(...queryTitles(unit.parsed).map(t => normalizeTitle(t).length)) <= 3;
    const doubleConfirmed = /^v\d+$/i.test(unit.parsed.filename_vndb_id ?? "") && unit.parsed.brand_raw && best?.reasons.includes("known_vndb_ref") && best?.reasons.includes("brand_match");
    const miniFd = /ミニアフター|mini[\s-]*(?:after|fd)/i.test(queryTitles(unit.parsed).join(" ")) &&
      best?.refs.some(ref => ref.source === "vndb" && ref.entity_kind === "work");
    let status = high ? "auto_approved" : "pending_human";
    let confidence = high ? "high" : best ? best.score >= 70 ? "medium" : "low" : "unmatched";
    let note = high ? "deterministic title, identity and metadata agreement" : "candidate requires human confirmation";
    if (best && !consistentIdentity) note = "candidate has conflicting work identities";
    let role = unit.resource_role;
    let primaryRef = null;
    let work = null;
    if (NON_WORK_ROLES.has(role)) { status = "rejected"; confidence = "unmatched"; note = `non-work role: ${role}`; }
    else if (role === "collection") { status = "hold"; confidence = "unmatched"; note = "collection held in MVP"; }
    else if (short && !doubleConfirmed) { status = "pending_human"; confidence = "low"; note = "short ambiguous title requires human confirmation"; }
    else if (high) {
      primaryRef = `${best.source}:${best.external_id}`;
      const exact = works.get(primaryRef);
      if (exact && !compatibleWorkRefs(exact.selected_refs, best.refs)) {
        status = "pending_human"; note = "registered work identity conflicts with candidate";
      } else {
        work = exact ?? [...works.values()].find(existing => sameIdentity({ refs: existing.selected_refs }, best));
      }
      if (status !== "auto_approved") {
        work = null;
      } else if (role !== "main" && !miniFd && !work) {
        status = "pending_human"; note = "auxiliary resource needs a confirmed parent work";
      } else {
        if (miniFd) { role = "main"; note = "standalone mini-fd"; }
        const compatible = candidates.filter(c => sameIdentity(best, c));
        const evidence = compatible.map(c => ({ cache_id: c.cache_id, response_hash: c.response_hash }));
        work ??= { work_key: randomUUID(), primary_ref: primaryRef, selected_refs: [], selected_evidence: {}, overrides: {} };
        work.selected_refs = uniqueRefs([...work.selected_refs, ...best.refs]);
        const cacheRefs = [...new Map([...(work.selected_evidence.cache_refs ?? []), ...evidence].map(r => [r.cache_id, r])).values()].sort((a, b) => a.cache_id - b.cache_id);
        work.selected_evidence = { ...work.selected_evidence, cache_refs: cacheRefs };
        works.set(work.primary_ref, work);
        registry.push({ ...work });
        primaryRef = work.primary_ref;
      }
    }
    if (status !== "auto_approved") { work = null; primaryRef = null; }
    const evidence = work?.selected_evidence.cache_refs ?? [...new Map(candidates.map(c => [c.cache_id, { cache_id: c.cache_id, response_hash: c.response_hash }])).values()];
    decisions.push({ unit_key: unit.unit_key, input_hash: unit.input_hash, primary_ref: primaryRef,
      release_key: `openlist:${hash(unit.source_key)}`, resolved_role: role,
      match_confidence: confidence, review_status: status, decision_source: "rule", candidates,
      review_basis: { input_hash: unit.input_hash, rule_version: RULE_VERSION, cache_refs: evidence }, review_note: note });
  }
  const selectedWorks = [...new Map(registry.map(w => [w.primary_ref, w])).values()];
  const finalWork = new Map(selectedWorks.map(work => [work.primary_ref, work]));
  for (const review of decisions) {
    if (review.review_status === "auto_approved") {
      review.review_basis.cache_refs = finalWork.get(review.primary_ref).selected_evidence.cache_refs;
    }
  }
  return { works: selectedWorks, reviews: decisions };
}

export const WRITE_REVIEWS_SQL = `
LOCK TABLE work_registry, reviews IN SHARE ROW EXCLUSIVE MODE;
DO $guard$
BEGIN
  IF EXISTS (SELECT FROM jsonb_array_elements({{json}}->'reviews') r
    JOIN units u ON u.unit_key = (r->>'unit_key')::uuid WHERE u.input_hash <> r->>'input_hash') THEN
    RAISE EXCEPTION 'Input changed during ranking; rerun offline review';
  END IF;
END $guard$;
INSERT INTO work_registry (work_key, primary_ref, selected_refs, selected_evidence)
SELECT (w->>'work_key')::uuid, w->>'primary_ref', w->'selected_refs', w->'selected_evidence'
FROM jsonb_array_elements({{json}}->'works') w
ON CONFLICT (primary_ref) DO UPDATE SET selected_refs = EXCLUDED.selected_refs,
  selected_evidence = EXCLUDED.selected_evidence, updated_at = NOW()
WHERE NOT EXISTS (SELECT FROM reviews r WHERE r.work_key = work_registry.work_key AND r.decision_source = 'human');
INSERT INTO reviews (unit_key, work_key, release_key, resolved_role, match_confidence,
    review_status, decision_source, candidates, review_basis, review_note, reviewed_at)
SELECT (r->>'unit_key')::uuid, w.work_key, r->>'release_key', r->>'resolved_role', r->>'match_confidence',
  r->>'review_status', 'rule', r->'candidates', r->'review_basis', r->>'review_note', NOW()
FROM jsonb_array_elements({{json}}->'reviews') r LEFT JOIN work_registry w ON w.primary_ref = r->>'primary_ref'
ON CONFLICT (unit_key) DO UPDATE SET work_key = EXCLUDED.work_key,
  release_key = EXCLUDED.release_key, resolved_role = EXCLUDED.resolved_role,
  match_confidence = EXCLUDED.match_confidence, review_status = EXCLUDED.review_status,
  decision_source = EXCLUDED.decision_source, candidates = EXCLUDED.candidates,
  review_basis = EXCLUDED.review_basis, review_note = EXCLUDED.review_note, reviewed_at = EXCLUDED.reviewed_at
WHERE reviews.decision_source IS DISTINCT FROM 'human';
DELETE FROM work_registry w WHERE w.overrides = '{}'::jsonb
  AND NOT EXISTS (SELECT FROM reviews r WHERE r.work_key = w.work_key);
SELECT jsonb_build_object('written_reviews', jsonb_array_length({{json}}->'reviews'),
  'selected_works', jsonb_array_length({{json}}->'works'));
`;

export async function rankAndReview(opts) {
  const data = await snapshot(opts, { cacheKinds: ["search", "batch_refs"] });
  const plan = planReviews(data);
  console.log(await execWithJsonStdin(WRITE_REVIEWS_SQL, plan));
  console.log(JSON.stringify(plan.reviews.map(r => ({ unit_id: data.units.find(u => u.unit_key === r.unit_key).parsed.unit_id,
    status: r.review_status, confidence: r.match_confidence, selected: r.primary_ref, note: r.review_note,
    best: r.candidates.slice(0, 2).map(c => ({ source: c.source, id: c.external_id, score: c.score, reasons: c.reasons })) })), null, 2));
}

if (direct(import.meta.url)) rankAndReview(options()).catch(error => { console.error(error.message); process.exitCode = 1; });
