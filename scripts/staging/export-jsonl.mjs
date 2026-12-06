#!/usr/bin/env node
import { createHash } from "node:crypto";
import { inputHash, inferMountScope } from "./load-units.mjs";
import { options, snapshot, hash, canonical, SUCCESS, RULE_VERSION, writeImmutable, direct } from "./pipeline.mjs";

export function nativeChinese(text) {
  if (typeof text !== "string" || /机器翻译|機器翻譯|machine.translat/i.test(text)) return false;
  const han = (text.match(/\p{Script=Han}/gu) ?? []).length;
  const kana = (text.match(/[\p{Script=Hiragana}\p{Script=Katakana}]/gu) ?? []).length;
  return han >= 20 && kana <= Math.max(2, han * .02) && (text.match(/[的了是在与這这是为為]/g) ?? []).length >= 2;
}

export function chineseSummary(text) {
  if (typeof text !== "string") return null;
  // Bangumi editors sometimes append the Japanese source under an explicit heading.
  const chinese = text.split(/(?:^|\r?\n)\s*(?:简介原文|簡介原文|日文原文|日语原文|日語原文|原文日文)\s*[:：]/u)[0].trim();
  return nativeChinese(chinese) ? chinese : null;
}

function safeUrl(value) {
  try {
    const url = new URL(value);
    if (!["https:", "http:"].includes(url.protocol) || url.username || url.password) return null;
    for (const key of [...url.searchParams.keys()]) if (/token|secret|api.?key|authorization|password/i.test(key)) url.searchParams.delete(key);
    return url.href;
  } catch { return null; }
}

function stripBbcode(value) { return (value ?? "").replace(/\[\/?(?:url|b|i|u|s|quote|spoiler|code)(?:=[^\]]*)?\]/gi, "").trim(); }

function mergeFields(work, evidence) {
  const nextRef = work.selected_refs.find(ref => `nextmoe:${ref.external_id}` === work.primary_ref && ref.source === "nextmoe") ?? work.selected_refs.find(ref => ref.source === "nextmoe");
  const nextDetail = evidence.find(c => c.source === "nextmoe" && c.kind === "detail" && String(c.response.id) === nextRef?.external_id);
  const next = nextDetail?.response ?? evidence.filter(c => c.source === "nextmoe").flatMap(c => c.response.items ?? []).find(item => String(item.id) === nextRef?.external_id);
  if (nextRef && !nextDetail) throw new Error(`Selected NextMoe work lacks reviewed detail evidence: ${work.work_key}`);
  const vnId = work.selected_refs.find(ref => ref.source === "vndb" && ref.entity_kind === "work")?.external_id;
  const vn = evidence.filter(c => c.source === "vndb").flatMap(c => c.response.results ?? []).find(item => item.id === vnId);
  const bgId = work.selected_refs.find(ref => ref.source === "bangumi" && ref.entity_kind === "work")?.external_id;
  const bgCache = evidence.find(c => c.source === "bangumi" && c.kind === "detail" && String(c.response.id) === bgId);
  const bg = bgCache?.response;
  const provenance = {};
  const titles = [];
  for (const [lang, entry] of Object.entries(next?.localized ?? {})) {
    if (!entry.is_machine && entry.value) titles.push({ lang, value: entry.value, is_machine: false, source: "nextmoe" });
  }
  for (const entry of next?.titles ?? []) {
    const value = entry.value ?? entry.title;
    if (value && !entry.is_machine && entry.lang && !titles.some(t => t.lang === entry.lang && t.value === value)) titles.push({ lang: entry.lang, value, is_machine: false, source: "nextmoe" });
  }
  for (const entry of vn?.titles ?? []) if (!titles.some(t => t.lang === entry.lang)) titles.push({ lang: entry.lang, value: entry.title, is_machine: false, source: "vndb" });
  if (bg?.name_cn && !titles.some(t => t.lang === "zh-Hans")) titles.push({ lang: "zh-Hans", value: bg.name_cn, is_machine: false, source: "bangumi" });
  const chosenTitle = titles.find(t => t.lang === "zh-Hans") ?? titles.find(t => t.lang === "ja") ?? titles[0];
  const title = chosenTitle?.value ?? next?.display_name ?? vn?.title ?? bg?.name;
  if (!title) throw new Error(`Work has no reviewed title: ${work.work_key}`);
  provenance.title_primary = chosenTitle?.source ?? (next ? "nextmoe" : vn ? "vndb" : "bangumi");
  provenance.titles = Object.fromEntries(titles.map(t => [t.lang, t.source]));
  const intros = new Map();
  for (const intro of next?.intros ?? []) if (intro.value && (!intros.has(intro.lang) || (intros.get(intro.lang).is_machine && !intro.is_machine))) {
    intros.set(intro.lang, { lang: intro.lang, value: intro.value, is_machine: Boolean(intro.is_machine), source: "nextmoe" });
  }
  if (vn?.description && !intros.has("en")) intros.set("en", { lang: "en", value: stripBbcode(vn.description), is_machine: false, source: "vndb" });
  const nativeSummary = chineseSummary(bg?.summary);
  if ((!intros.has("zh-Hans") || intros.get("zh-Hans").is_machine) && nativeSummary) {
    intros.set("zh-Hans", { lang: "zh-Hans", value: nativeSummary, is_machine: false, source: "bangumi" });
  }
  provenance.intros = Object.fromEntries([...intros].map(([lang, intro]) => [lang, intro.source]));
  const otherR18Evidence = evidence.some(c => {
    const selectedIds = new Set(work.selected_refs.filter(ref => ref.source === c.source && ref.entity_kind === "work").map(ref => ref.external_id));
    const items = c.source === "nextmoe" ? c.kind === "detail" ? [c.response] : c.response.items ?? [] :
      c.source === "vndb" ? c.response.results ?? [] : c.kind === "detail" ? [c.response] : c.response.data ?? [];
    return items.some(item => selectedIds.has(String(item.id)) && (item.content_rating === "r18" || item.content_limit === "nsfw" ||
      item.has_ero === true || item.minage >= 18 || item.nsfw === true));
  });
  const r18 = otherR18Evidence || next?.content_rating === "r18" || next?.content_limit === "nsfw" || vn?.has_ero === true ||
    vn?.minage >= 18 || (next?.releases ?? []).some(r => r.minage >= 18 || r.min_age >= 18 || r.content_rating === "r18") || bg?.nsfw === true;
  const explicitSafe = next?.content_rating === "all_ages" || bg?.nsfw === false;
  const rating = r18 || !explicitSafe ? "nsfw" : "sfw";
  provenance.content_rating = r18 ? "r18_source_consensus" : explicitSafe ? (next ? "nextmoe" : "bangumi") : "conservative_nsfw";
  const date = next?.release_date ?? vn?.released ?? bg?.date ?? null;
  provenance.release_date = next?.release_date ? "nextmoe" : vn?.released ? "vndb" : bg?.date ? "bangumi" : null;
  const companies = next?.companies?.length ? next.companies.map(c => ({ name: c.display_name, role: c.attribution_role ?? c.company_kind ?? "developer" })) :
    (vn?.developers ?? []).map(c => ({ name: c.original || c.name, role: "developer" }));
  provenance.companies = next?.companies?.length ? "nextmoe" : vn?.developers?.length ? "vndb" : null;
  const officialLinks = [];
  const addLink = (url, source) => { const safe = safeUrl(url); if (safe && !officialLinks.some(x => x.url === safe)) officialLinks.push({ url: safe, source }); };
  for (const item of next?.links ?? []) addLink(typeof item === "string" ? item : item.url ?? item.href, "nextmoe");
  for (const ref of work.selected_refs) {
    if (ref.source === "steam" && /^\d+$/.test(ref.external_id)) addLink(`https://store.steampowered.com/app/${ref.external_id}/`, "steam");
    if (ref.source === "dlsite" && /^(RJ|VJ)\d+$/i.test(ref.external_id)) addLink(`https://www.dlsite.com/maniax/work/=/product_id/${ref.external_id}.html`, "dlsite");
  }
  const media = [];
  for (const [kind, asset] of [["cover", next?.cover], ["cover_sfw", next?.cover_sfw], ["banner", next?.banner],
    ...(next?.screenshots ?? []).map(asset => ["screenshot", asset])]) {
    if (asset?.url && safeUrl(asset.url)) media.push({ kind, url: safeUrl(asset.url), width: asset.width ?? null,
      height: asset.height ?? null, sexual: asset.sexual ?? null, violence: asset.violence ?? null, source: "nextmoe" });
  }
  if (!media.some(m => m.kind === "cover") && vn?.image?.url) media.push({ kind: "cover", url: safeUrl(vn.image.url),
    width: vn.image.dims?.[0] ?? null, height: vn.image.dims?.[1] ?? null, sexual: vn.image.sexual, source: "vndb" });
  if (!media.some(m => m.kind === "cover") && bg?.images?.large) media.push({ kind: "cover", url: safeUrl(bg.images.large), sexual: null, source: "bangumi" });
  const fields = { title_primary: title, titles: titles.sort((a, b) => canonical(a).localeCompare(canonical(b))),
    aliases: [...new Set(titles.map(t => t.value).filter(t => t !== title))].sort(), release_date: date, companies,
    content_rating: rating, intros: [...intros.values()].sort((a, b) => a.lang.localeCompare(b.lang)),
    official_links: officialLinks.sort((a, b) => a.url.localeCompare(b.url)),
    media_candidates: media.sort((a, b) => canonical(a).localeCompare(canonical(b))) };
  const allowed = new Set(Object.keys(fields));
  for (const [key, value] of Object.entries(work.overrides ?? {})) {
    if (!allowed.has(key)) throw new Error(`Unsupported work override field: ${key}`);
    if (key === "content_rating" && (!['sfw', 'nsfw'].includes(value) || (r18 && value === "sfw"))) {
      throw new Error("A trusted R18 source prohibits a sfw override");
    }
    fields[key] = value; provenance[key] = "overrides";
  }
  return { ...fields, field_provenance: provenance };
}

export function buildExport(data, { schemaVersion = "1.0" } = {}) {
  if (schemaVersion !== "1.0") throw new Error("Only schema-version 1.0 is supported");
  const cache = new Map(data.cache.map(c => [c.cache_id, c]));
  const reviews = new Map(data.reviews.map(r => [r.unit_key, r]));
  const works = new Map(data.works.map(w => [w.work_key, w]));
  const groups = new Map();
  const excluded = { pending_human: 0, hold: 0, rejected: 0, stale: 0 };
  let approved = 0;
  for (const unit of data.units) {
    const review = reviews.get(unit.unit_key);
    const reason = !unit.is_active ? "inactive" : review?.review_status ?? "unreviewed";
    if (!unit.is_active || !["approved", "auto_approved"].includes(review?.review_status)) {
      excluded[reason] = (excluded[reason] ?? 0) + 1; continue;
    }
    if (!review.work_key || !review.release_key || !review.resolved_role) throw new Error(`Missing work_key/release_key/resolved_role: ${unit.source_key}`);
    if (review.extra_targets != null) throw new Error(`Nonempty extra_targets are unsupported: ${unit.source_key}`);
    if (!review.review_basis?.rule_version || review.review_basis.input_hash !== unit.input_hash || inputHash(unit.parsed) !== unit.input_hash) {
      throw new Error(`Input hash mismatch; mark stale and re-review: ${unit.source_key}`);
    }
    if (!Array.isArray(review.review_basis.cache_refs) || !review.review_basis.cache_refs.length) throw new Error(`Missing cache evidence: ${unit.source_key}`);
    for (const ref of review.review_basis.cache_refs) {
      const current = cache.get(ref.cache_id);
      if (!current || current.response_hash !== ref.response_hash ||
          hash({ http_status: current.http_status, result_status: current.result_status, response: current.response }) !== current.response_hash) {
        throw new Error(`Cache response_hash mismatch; mark stale and re-review: cache_id=${ref.cache_id}`);
      }
      if (!SUCCESS.has(current.result_status)) throw new Error(`Non-success cache evidence: ${ref.cache_id}`);
    }
    if (!works.has(review.work_key)) throw new Error(`Unregistered work_key: ${review.work_key}`);
    const group = groups.get(review.work_key) ?? []; group.push({ unit, review }); groups.set(review.work_key, group);
    approved++;
  }
  const identities = new Map();
  for (const workKey of groups.keys()) {
    const work = works.get(workKey);
    if (!Array.isArray(work.selected_refs) || !work.selected_refs.length) throw new Error(`Missing selected_refs: ${workKey}`);
    for (const ref of work.selected_refs) {
      if (!ref.source || !ref.external_id || !["work", "release"].includes(ref.entity_kind) ||
        (ref.source === "vndb" && /^r\d+$/i.test(ref.external_id) && ref.entity_kind === "work")) throw new Error(`Invalid selected_ref on ${workKey}`);
      if (ref.entity_kind !== "work") continue;
      const key = `${ref.source}:${ref.external_id}`;
      if (identities.has(key) && identities.get(key) !== workKey) throw new Error(`Cross-work selected_refs conflict: ${key}`);
      identities.set(key, workKey);
    }
  }
  const releaseKeys = new Set();
  const rows = [...groups].sort(([a], [b]) => a.localeCompare(b)).map(([workKey, entries]) => {
    const work = works.get(workKey);
    const proof = new Map(entries.flatMap(({ review }) => review.review_basis.cache_refs).map(ref => [ref.cache_id, ref]));
    for (const ref of work.selected_evidence.cache_refs ?? []) {
      if (!proof.has(ref.cache_id) || proof.get(ref.cache_id).response_hash !== ref.response_hash) throw new Error(`Unreviewed selected work evidence: ${workKey}`);
    }
    const evidence = [...proof.keys()].map(id => cache.get(id));
    const fields = mergeFields(work, evidence);
    const releases = entries.sort((a, b) => a.review.release_key.localeCompare(b.review.release_key)).map(({ unit, review }) => {
      if (releaseKeys.has(review.release_key)) throw new Error(`Duplicate release_key: ${review.release_key}`);
      releaseKeys.add(review.release_key);
      const parsed = unit.parsed;
      const files = [...parsed.files].sort((a, b) => a.part_no - b.part_no);
      if (!files.length || files.length !== parsed.part_count || new Set(files.map(f => f.path)).size !== files.length ||
        files.some((file, index) => file.part_no !== index + 1 || !file.path || !file.name || !safeUrl(file.page_url))) {
        throw new Error(`Incomplete multipart coverage: ${unit.source_key}`);
      }
      return { release_key: review.release_key, resource_role: review.resolved_role, languages: parsed.languages,
        game_version: parsed.game_version, localization_type: parsed.localization_type,
        localization_groups: parsed.localization_groups, platform_or_source: parsed.platform_or_source,
        edition_tags: parsed.edition_tags, censorship_tags: parsed.censorship_tags,
        mirrors: [{ provider: "openlist", namespace: inferMountScope(parsed), source_key: unit.source_key,
          dir: parsed.dir, path: files.length === 1 ? files[0].path : null,
          files: files.map(({ part_no, path, name, page_url }) => ({ part_no, path, name, page_url })) }] };
    });
    const snapshots = [...new Set(entries.map(({ unit }) => unit.last_seen_snapshot))].sort();
    const versions = [...new Set(entries.map(({ review }) => review.review_basis.rule_version))].sort();
    const row = { schema_version: schemaVersion, snapshot_id: snapshots.length === 1 ? snapshots[0] : hash(snapshots),
      rule_version: versions.length === 1 ? versions[0] : versions.join("+"), work_key: workKey, ...fields,
      external_refs: [...work.selected_refs].sort((a, b) => canonical(a).localeCompare(canonical(b))), releases,
      review_basis: entries.map(({ unit, review }) => ({ unit_key: unit.unit_key, source_key: unit.source_key,
        review_status: review.review_status, decision_source: review.decision_source, ...review.review_basis })).sort((a, b) => a.source_key.localeCompare(b.source_key)) };
    return { ...row, content_hash: hash(row) };
  });
  const bytes = rows.length ? rows.map(canonical).join("\n") + "\n" : "";
  return { rows, bytes, stats: { target_units: data.units.length, included_units: approved, excluded,
    works: rows.length, releases: approved, mirrors: releasesCount(rows), file_parts: rows.flatMap(r => r.releases).flatMap(r => r.mirrors).reduce((n, m) => n + m.files.length, 0),
    sha256: createHash("sha256").update(bytes).digest("hex"), rule_version: RULE_VERSION } };
}

function releasesCount(rows) { return rows.flatMap(r => r.releases).reduce((n, r) => n + r.mirrors.length, 0); }

export async function exportData(data, opts) {
  const result = buildExport(data, { schemaVersion: opts["schema-version"] ?? "1.0" });
  const file = opts.out ?? (opts.all ? "data/exports/mvp_all_v2.jsonl" : "data/exports/mvp_sample_v2.jsonl");
  const write = await writeImmutable(file, result.bytes);
  return { ...result, stats: { ...result.stats, output: file, write } };
}

export async function exportJsonl(opts) {
  const result = await exportData(await snapshot(opts), opts);
  console.log(JSON.stringify(result.stats, null, 2));
  return result;
}

if (direct(import.meta.url)) exportJsonl(options(process.argv.slice(2), { out: { type: "string" }, "schema-version": { type: "string", default: "1.0" } }))
  .catch(error => { console.error(error.message); process.exitCode = 1; });
