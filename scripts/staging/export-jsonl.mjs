#!/usr/bin/env node
import { createHash } from "node:crypto";
import { inputHash, inferMountScope } from "./load-units.mjs";
import { options, snapshot, hash, canonical, SUCCESS, RULE_VERSION, writeImmutable, direct, normalizeRefs } from "./pipeline.mjs";

const japaneseHeading = /(?:^|\n)\s*(?:简介原文|簡介原文|日文原文|日语原文|日語原文|原文日文)\s*[:：]/u;

export function nativeChinese(text) {
  if (typeof text !== "string" || /机器翻译|機器翻譯|machine.translat/i.test(text)) return false;
  const han = (text.match(/\p{Script=Han}/gu) ?? []).length;
  const kana = (text.match(/[\p{Script=Hiragana}\p{Script=Katakana}]/gu) ?? []).length;
  return han >= 20 && kana <= Math.max(2, han * .02) && (text.match(/[的了是在与這这是为為]/g) ?? []).length >= 2;
}

export function chineseSummary(text) {
  if (typeof text !== "string") return null;
  // Bangumi editors sometimes append the Japanese source under an explicit heading.
  const chinese = cleanIntroText(text).split(japaneseHeading)[0].trim();
  return nativeChinese(chinese) ? chinese : null;
}

export function nativeJapanese(text) {
  if (typeof text !== "string" || /[们这为个着从对进过还没说让给]|以及/.test(text)) return false;
  const kana = (text.match(/[\p{Script=Hiragana}\p{Script=Katakana}]/gu) ?? []).length;
  const han = (text.match(/\p{Script=Han}/gu) ?? []).length;
  return kana >= 20 && kana / (kana + han) >= .15;
}

export function cleanIntroText(value) {
  const entities = { nbsp: " ", amp: "&", lt: "<", gt: ">", quot: '"', apos: "'" };
  return (value ?? "").replace(/&#(x[0-9a-f]+|\d+);/gi, (entity, code) => {
    const point = /^x/i.test(code) ? parseInt(code.slice(1), 16) : Number(code);
    return point <= 0x10ffff && !(point >= 0xd800 && point <= 0xdfff) ? String.fromCodePoint(point) : entity;
  }).replace(/&(nbsp|amp|lt|gt|quot|apos);/gi, (_, name) => entities[name.toLowerCase()])
    .replace(/\r\n?/g, "\n").replace(/\u00a0/g, " ")
    .replace(/\\([\[\]~*_])/g, "$1")
    .replace(/(?:^|\n)\s*\[From\s+\[url=[\s\S]*?\[\/url\]\]\s*$/i, "")
    // Some upstream URL tags put the closing angle bracket in their label.
    .replace(/\[url=<[^\]]*\]([^<>\n]*)>/gi, "$1")
    .replace(/\[\/?(?:url|b|i|u|s|quote|spoiler|code|list|\*)(?:[=\s][^\]]*)?\]/gi, "")
    .replace(/<(https?:\/\/[^>\s]+)>/gi, "$1")
    .replace(/\\(?=\n|$)/g, "").replace(/[\t \f\v]+$/gm, "")
    .replace(/\n{3,}/g, "\n\n").replace(/^[\t \n]+|[\t \n]+$/g, "");
}

function safeUrl(value) {
  try {
    const url = new URL(value);
    if (!["https:", "http:"].includes(url.protocol) || url.username || url.password) return null;
    for (const key of [...url.searchParams.keys()]) if (/token|secret|api.?key|authorization|password/i.test(key)) url.searchParams.delete(key);
    return url.href;
  } catch { return null; }
}

const aliasKey = value => value.normalize("NFKC").replace(/[’‘]/g, "'").replace(/[“”]/g, '"')
  .replace(/~/g, "～").replace(/\s+/g, " ").trim();
const normalizeTitleValue = value => value.includes("~") && value.includes("～") ? value.replace(/~/g, "～") : value;
const peripheralTitle = /\b(?:original\s+soundtrack|soundtrack|ost|artbook|fanbook|drama\s*cd|vocal\s+(?:collection|album))\b/i;
const hasKana = value => /[\p{Script=Hiragana}\p{Script=Katakana}]/u.test(value);
const area = asset => (asset?.width ?? 0) * (asset?.height ?? 0);

function officialLink(url, source) {
  const safe = safeUrl(url);
  if (!safe) return null;
  const parsed = new URL(safe);
  const host = parsed.hostname.toLowerCase();
  const domain = name => host === name || host.endsWith(`.${name}`);
  if (/erogamescape/i.test(host) || ["howlongtobeat.com", "wikidata.org", "wikipedia.org", "kungal.com"].some(domain) ||
      domain("hp.infoseek.co.jp") || (domain("patch.moe") && parsed.pathname === "/")) return null;
  parsed.hostname = host;
  parsed.pathname = parsed.pathname.replace(/\/index\.html?$/i, "/").replace(/\/$/, "") || "/";
  let label;
  if (domain("steampowered.com")) label = "Steam";
  else if (domain("ci-en.dlsite.com")) label = "Ci-en";
  else if (domain("dlsite.com")) label = "DLsite";
  else if (domain("vndb.org")) label = "VNDB";
  else if (["bgm.tv", "bangumi.tv", "chii.in"].some(domain)) label = "Bangumi";
  else if (["x.com", "twitter.com"].some(domain)) label = "官方 X";
  else if (["youtube.com", "youtu.be"].some(domain)) label = "YouTube";
  else if (domain("bilibili.com")) label = "Bilibili";
  else if (domain("weibo.com")) label = "官方微博";
  else if (domain("booth.pm")) label = "BOOTH";
  else if (domain("itch.io")) label = "itch.io";
  else if (domain("facebook.com")) label = "Facebook";
  else if (domain("instagram.com")) label = "Instagram";
  else if (["dmm.co.jp", "dmm.com"].some(domain)) label = "FANZA";
  else if (["jast.games", "jastusa.com"].some(domain)) label = "JAST USA";
  else if (["mangagamer.com", "mangagamer.org"].some(domain)) label = "MangaGamer";
  else if (domain("store.hikarifield.co.jp")) label = "HIKARI FIELD 商城";
  else if (domain("hikarifield.co.jp")) label = "中文官网";
  else if (domain("store.onstove.com")) label = "STOVE";
  else if (domain("oo.parts")) label = "OOParts";
  else label = /(?:^|\/)(?:trial|download|dl|patch)(?:[./_-]|$)/i.test(parsed.pathname) || /^#trial(?:\b|$)/i.test(parsed.hash) ? "体验版 / 补丁" : "官方网站";
  parsed.hash = "";
  return { url: parsed.href, source, label, key: host.replace(/^www\./, "") + parsed.pathname + parsed.search };
}

function mergeMedia(next, vn, bg) {
  const media = [];
  const candidates = [];
  const usable = asset => asset?.source !== "censored" && safeUrl(asset?.url);
  for (const asset of [next?.cover, ...(next?.covers ?? [])]) {
    const url = usable(asset);
    if (!url) continue;
    const existing = candidates.find(item => item.url === url);
    if (existing) {
      const pinned = existing.portrait_pinned || asset.portrait_pinned;
      if (area(asset) > area(existing)) Object.assign(existing, asset, { url });
      existing.portrait_pinned = pinned;
    }
    else candidates.push({ ...asset, url });
  }
  let portraits = candidates.filter(asset => asset.height > asset.width && asset.width > 0);
  if (portraits.some(asset => asset.width >= 400)) portraits = portraits.filter(asset => asset.width >= 400);
  portraits.sort((a, b) => Number(b.width >= 600 && b.portrait_pinned === true) - Number(a.width >= 600 && a.portrait_pinned === true) || area(b) - area(a));
  const add = (kind, asset, source = "nextmoe") => {
    const url = usable(asset);
    if (url) media.push({ kind, url, width: asset.width ?? null, height: asset.height ?? null,
      sexual: asset.sexual ?? null, violence: asset.violence ?? null, source });
  };
  if (portraits.length) add("cover", portraits[0]);
  else {
    add("cover", next?.cover);
    if (!media.length) add("cover", { ...vn?.image, width: vn?.image?.dims?.[0], height: vn?.image?.dims?.[1] }, "vndb");
    if (!media.length) add("cover", { url: bg?.images?.large }, "bangumi");
  }
  const coverUrl = media.find(item => item.kind === "cover")?.url;
  if (safeUrl(next?.cover_sfw?.url) !== coverUrl) add("cover_sfw", next?.cover_sfw);
  const banner = next?.banner;
  if (usable(banner) && safeUrl(banner.url) !== coverUrl && banner.width >= 640 && banner.width > banner.height) add("banner", banner);
  else {
    let landscape = [banner, ...(next?.covers ?? []), ...(next?.screenshots ?? [])]
      .filter(asset => usable(asset) && safeUrl(asset.url) !== coverUrl && asset.width > asset.height);
    if (landscape.some(asset => asset.width >= 640)) landscape = landscape.filter(asset => asset.width >= 640);
    const maxArea = Math.max(0, ...landscape.map(area));
    const qualityTier = asset => asset.width >= 1280 || area(asset) === maxArea;
    const safety = asset => ({ safe: 3, suggestive: 2, explicit: 1 })[asset.sexual] ?? 0;
    const hasHd = landscape.some(asset => asset.width >= 640);
    landscape.sort((a, b) => hasHd ? Number(qualityTier(b)) - Number(qualityTier(a)) || safety(b) - safety(a) || area(b) - area(a) : area(b) - area(a));
    add("banner", landscape[0]);
  }
  for (const asset of next?.screenshots ?? []) add("screenshot", asset);
  const priority = { cover: 0, cover_sfw: 1, banner: 2, screenshot: 3 };
  return media.map((asset, index) => ({ asset, index })).sort((a, b) => priority[a.asset.kind] - priority[b.asset.kind] ||
    area(b.asset) - area(a.asset) || a.index - b.index || a.asset.url.localeCompare(b.asset.url)).map(({ asset }) => asset);
}

function mergeFields(work, evidence, entries) {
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
  const aliasCandidates = [];
  const addAlias = (value, source) => {
    if (value?.trim() && !peripheralTitle.test(value)) aliasCandidates.push({
      value: normalizeTitleValue(value.trim()).replace(/[Ⅰ-Ⅻ]/gu, char => char.normalize("NFKC")), source });
  };
  const addTitle = (lang, raw, source) => {
    if (!raw?.trim()) return;
    const parts = /^zh(?:-|$)/.test(lang) ? raw.split(/\s+\|\s+/) : [raw];
    const value = normalizeTitleValue(parts[0].trim());
    for (const part of parts.slice(1)) addAlias(part, source);
    if (!titles.some(t => t.lang === lang && t.value === value)) titles.push({ lang, value, is_machine: false, source });
  };
  for (const [lang, entry] of Object.entries(next?.localized ?? {})) {
    if (!entry.is_machine && entry.value) addTitle(lang, entry.value, "nextmoe");
  }
  for (const entry of next?.titles ?? []) {
    const value = entry.value ?? entry.title;
    if (value && !entry.is_machine) {
      if (entry.lang) addTitle(entry.lang, value, "nextmoe");
      else addAlias(value, "nextmoe");
    }
  }
  for (const entry of vn?.titles ?? []) {
    if (!titles.some(t => t.lang === entry.lang)) addTitle(entry.lang, entry.title, "vndb");
    else addAlias(entry.title, "vndb");
  }
  if (bg?.name_cn && !titles.some(t => t.lang === "zh-Hans")) addTitle("zh-Hans", bg.name_cn, "bangumi");
  if (!titles.some(t => t.lang === "ja")) {
    const english = titles.filter(t => t.lang === "en").map(t => t.value);
    if (bg?.name?.trim() && (/[\p{Script=Han}\p{Script=Hiragana}\p{Script=Katakana}]/u.test(bg.name) ||
      (next?.olang === "ja" && !english.includes(bg.name)))) addTitle("ja", bg.name, "bangumi");
    else {
      const original = (next?.titles ?? []).find(t => !t.is_machine && !peripheralTitle.test(t.value ?? t.title ?? "") &&
        hasKana(t.value ?? t.title ?? ""));
      if (original) addTitle("ja", original.value ?? original.title, "nextmoe");
    }
  }
  const chosenTitle = titles.find(t => t.lang === "zh-Hans") ?? titles.find(t => t.lang === "ja") ?? titles[0];
  const rawTitle = chosenTitle?.value ?? next?.display_name ?? vn?.title ?? bg?.name;
  const title = rawTitle && normalizeTitleValue(rawTitle.split(/\s+\|\s+/)[0]);
  if (!title) throw new Error(`Work has no reviewed title: ${work.work_key}`);
  for (const entry of titles) addAlias(entry.value, entry.source);
  const aliasesByKey = new Map();
  for (const candidate of aliasCandidates) {
    const key = aliasKey(candidate.value);
    if (key !== aliasKey(title) && !aliasesByKey.has(key)) aliasesByKey.set(key, candidate);
  }
  // The ASCII Roman variant intentionally remains searchable even when NFKC
  // gives it the same comparison key as the display title.
  if (/[Ⅰ-Ⅻ]/u.test(title)) {
    const variant = title.replace(/[Ⅰ-Ⅻ]/gu, char => char.normalize("NFKC"));
    aliasesByKey.set(aliasKey(variant), { value: variant, source: chosenTitle?.source ?? "nextmoe" });
  }
  const aliases = [...aliasesByKey.values()].sort((a, b) => a.value.localeCompare(b.value));
  provenance.title_primary = chosenTitle?.source ?? (next ? "nextmoe" : vn ? "vndb" : "bangumi");
  provenance.titles = Object.fromEntries(titles.map(t => [t.lang, t.source]));
  const aliasSources = ["nextmoe", "vndb", "bangumi"].sort((a, b) => aliases.filter(alias => alias.source === b).length - aliases.filter(alias => alias.source === a).length);
  provenance.aliases = aliases.length ? aliasSources[0] : null;
  const intros = new Map();
  const recoveredChinese = [];
  for (const intro of next?.intros ?? []) {
    let value = cleanIntroText(intro.value);
    if (intro.lang === "ja") value = value.split(/\n\s*\n/).filter(para => {
      const han = (para.match(/\p{Script=Han}/gu) ?? []).length;
      const chinese = !hasKana(para) && han >= 15 && (nativeChinese(para) ||
        (para.match(/[们这为个着从对进过还没说让给]/g) ?? []).length >= 2 || (para.match(/[的了是在与]/g) ?? []).length >= 3);
      if (chinese) recoveredChinese.push(para);
      return !chinese;
    }).join("\n\n");
    if (value && (!intros.has(intro.lang) || (intros.get(intro.lang).is_machine && !intro.is_machine))) {
      intros.set(intro.lang, { lang: intro.lang, value, is_machine: Boolean(intro.is_machine), source: "nextmoe" });
    }
  }
  const recovered = recoveredChinese.join("\n\n");
  if ((!intros.has("zh-Hans") || intros.get("zh-Hans").is_machine) && nativeChinese(recovered)) {
    intros.set("zh-Hans", { lang: "zh-Hans", value: recovered, is_machine: false, source: "nextmoe" });
  }
  const vnSummary = cleanIntroText(vn?.description);
  if (vnSummary && !intros.has("en")) intros.set("en", { lang: "en", value: vnSummary, is_machine: false, source: "vndb" });
  const nativeSummary = chineseSummary(bg?.summary);
  if ((!intros.has("zh-Hans") || intros.get("zh-Hans").is_machine) && nativeSummary) {
    intros.set("zh-Hans", { lang: "zh-Hans", value: nativeSummary, is_machine: false, source: "bangumi" });
  }
  const cleanBgSummary = cleanIntroText(bg?.summary);
  const bgSummary = cleanBgSummary.split(japaneseHeading).at(-1).trim();
  const ja = intros.get("ja");
  if (nativeJapanese(bgSummary) && (!ja || ja.is_machine || !nativeJapanese(ja.value) || (ja.value.match(/。 /g) ?? []).length >= 2)) {
    intros.set("ja", { lang: "ja", value: bgSummary, is_machine: false, source: "bangumi" });
  }
  provenance.intros = Object.fromEntries([...intros].map(([lang, intro]) => [lang, intro.source]));
  const localR18 = entries.some(({ unit }) => [...(unit.parsed.edition_tags ?? []), ...(unit.parsed.censorship_tags ?? []),
    ...(unit.parsed.files ?? []).map(file => file.name)].some(value => /18禁|r18|無修正|无修正/i.test(value)));
  const releaseR18 = item => (item?.releases ?? []).some(r => Number(r.minage ?? r.min_age) >= 18 || r.content_rating === "r18");
  const safeRelease = item => (item?.releases ?? []).some(r => (r.minage ?? r.min_age) != null && Number(r.minage ?? r.min_age) < 18);
  const safeSource = bg?.nsfw === false ? "bangumi" : vn?.has_ero === false ? "vndb" :
    next?.content_rating === "all_ages" || safeRelease(next) ? "nextmoe" : null;
  const trustedNextR18 = item => item.content_rating === "r18" && !(item.content_limit === "sfw" && !releaseR18(item) && !releaseR18(next) &&
    (bg?.nsfw === false || vn?.has_ero === false || safeRelease(next) || safeRelease(item)) && !localR18);
  const otherR18Evidence = evidence.some(c => {
    const selectedIds = new Set(work.selected_refs.filter(ref => ref.source === c.source && ref.entity_kind === "work").map(ref => ref.external_id));
    const items = c.source === "nextmoe" ? c.kind === "detail" ? [c.response] : c.response.items ?? [] :
      c.source === "vndb" ? c.response.results ?? [] : c.kind === "detail" ? [c.response] : c.response.data ?? [];
    return items.some(item => selectedIds.has(String(item.id)) && ((c.source === "nextmoe" ? trustedNextR18(item) : item.content_rating === "r18") ||
      item.content_limit === "nsfw" || item.has_ero === true || Number(item.minage ?? item.min_age) >= 18 || item.nsfw === true || releaseR18(item)));
  });
  const r18 = otherR18Evidence || (next && trustedNextR18(next)) || next?.content_limit === "nsfw" || vn?.has_ero === true ||
    Number(vn?.minage) >= 18 || releaseR18(next) || bg?.nsfw === true;
  const rating = r18 || !safeSource ? "nsfw" : "sfw";
  provenance.content_rating = r18 ? "r18_source_consensus" : safeSource ?? "conservative_nsfw";
  const date = next?.release_date ?? vn?.released ?? bg?.date ?? null;
  provenance.release_date = next?.release_date ? "nextmoe" : vn?.released ? "vndb" : bg?.date ? "bangumi" : null;
  const companyCandidates = next?.companies?.length ? next.companies.map(c => ({ name: c.display_name, role: c.attribution_role ?? c.role ?? c.company_kind })) :
    (vn?.developers ?? []).map(c => ({ name: c.original || c.name, role: c.role }));
  const uniqueCompanies = [...new Map(companyCandidates.filter(c => c.name).map(c => {
    const company = { name: c.name, role: c.role === "publisher" ? "publisher" : "developer" };
    return [canonical(company), company];
  })).values()];
  const storeCompany = c => c.role === "publisher" && /^(?:DLsite|FANZA(?:\s*GAMES)?|DMM(?:\.com)?|Steam)$/i.test(c.name);
  const companies = uniqueCompanies.some(c => !storeCompany(c)) ? uniqueCompanies.filter(c => !storeCompany(c)) : uniqueCompanies;
  provenance.companies = next?.companies?.length ? "nextmoe" : vn?.developers?.length ? "vndb" : null;
  const officialLinks = [];
  const addLink = (url, source) => {
    const candidate = officialLink(url, source);
    if (!candidate) return;
    const old = officialLinks.find(item => item.key === candidate.key);
    if (old) {
      if (old.source === "nextmoe" && source !== "nextmoe") old.source = source;
    } else officialLinks.push(candidate);
  };
  for (const item of next?.links ?? []) addLink(typeof item === "string" ? item : item.url ?? item.href, "nextmoe");
  for (const ref of work.selected_refs) {
    if (ref.source === "vndb" && /^v\d+$/i.test(ref.external_id)) addLink(`https://vndb.org/${ref.external_id}`, "vndb");
    if (ref.source === "bangumi" && /^\d+$/.test(ref.external_id)) addLink(`https://bgm.tv/subject/${ref.external_id}`, "bangumi");
    if (ref.source === "steam" && /^\d+$/.test(ref.external_id)) addLink(`https://store.steampowered.com/app/${ref.external_id}/`, "steam");
    if (ref.source === "dlsite" && /^(RJ|VJ)\d+$/i.test(ref.external_id)) addLink(`https://www.dlsite.com/maniax/work/=/product_id/${ref.external_id}.html`, "dlsite");
  }
  const linkSources = [...new Set(officialLinks.map(link => link.source))].sort();
  provenance.official_links = linkSources.length > 1 ? linkSources : linkSources[0] ?? null;
  const fields = { title_primary: title, titles: titles.sort((a, b) => canonical(a).localeCompare(canonical(b))),
    aliases: aliases.map(alias => alias.value), release_date: date, companies,
    content_rating: rating, intros: [...intros.values()].sort((a, b) => a.lang.localeCompare(b.lang)),
    official_links: officialLinks.sort((a, b) => a.url.localeCompare(b.url)).map(({ key, ...link }) => link),
    media_candidates: mergeMedia(next, vn, bg) };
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
  const works = new Map(data.works.map(w => [w.work_key, { ...w,
    selected_refs: Array.isArray(w.selected_refs) ? normalizeRefs(w.selected_refs) : w.selected_refs }]));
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
    const fields = mergeFields(work, evidence, entries);
    const releases = entries.sort((a, b) => a.review.release_key.localeCompare(b.review.release_key)).map(({ unit, review }) => {
      if (releaseKeys.has(review.release_key)) throw new Error(`Duplicate release_key: ${review.release_key}`);
      releaseKeys.add(review.release_key);
      const parsed = unit.parsed;
      const files = [...parsed.files].sort((a, b) => a.part_no - b.part_no);
      if (!files.length || files.length !== parsed.part_count || new Set(files.map(f => f.path)).size !== files.length ||
        files.some((file, index) => file.part_no !== index + 1 || !file.path || !file.name || !safeUrl(file.page_url))) {
        throw new Error(`Incomplete multipart coverage: ${unit.source_key}`);
      }
      const rewrite = value => /^ren'?py\s*rewrite$/i.test(value);
      const editionTags = [...new Set([...(parsed.edition_tags ?? []).filter(tag => !["18禁ゲーム", "一般ゲーム", "同人ゲーム"].includes(tag)),
        ...(parsed.localization_groups ?? []).filter(rewrite)])];
      return { release_key: review.release_key, resource_role: review.resolved_role, languages: parsed.languages,
        game_version: parsed.game_version, localization_type: parsed.localization_type,
        localization_groups: (parsed.localization_groups ?? []).filter(group => !rewrite(group)), platform_or_source: parsed.platform_or_source,
        edition_tags: editionTags, censorship_tags: parsed.censorship_tags,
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
