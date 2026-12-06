#!/usr/bin/env node

/**
 * 调用 .env 中的 NextMoe / VNDB / Bangumi 凭据（仅通过环境变量读取，不读取/不打印 .env 文件或密钥值）
 * 对本次 OpenList 英文名审计与修正结果进行全量 API 实测验证：
 *   1. 验证修正后的标题在 NextMoe / VNDB / Bangumi 的命中率与字段对齐度；
 *   2. 对比 fragment_en / bilingual_split / dirty_title 样本“修复前错误 title_en 或残缺 title_zh”与“修复后标题”的检索差异；
 *   3. 自动检测可能残留的错分、漏修、拼写/符号偏差及 18 条 uncertain 条目的官方真值；
 *   4. 输出 data/openlist_en_audit/api_verify_results.jsonl 与 api_verify_summary.json。
 *
 * 运行示例：
 *   node --env-file-if-exists=.env scripts/verify-openlist-en-fixes.mjs --scope all
 */

import crypto from "node:crypto";
import { existsSync } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { parseArgs } from "node:util";

const { values } = parseArgs({
  options: {
    scope: { type: "string", default: "all" }, // changed | all
  },
});

const AUDIT_DIR = path.resolve("data/openlist_en_audit");
const CACHE_DIR = path.join(AUDIT_DIR, "api_cache");
const PARSED_JSONL = path.resolve("data/openlist_parsed.jsonl");

const NEXTMOE_BASE = "https://api.nextmoe.dev";
const VNDB_VN_URL = "https://api.vndb.org/kana/vn";
const BANGUMI_BASE = "https://api.bgm.tv";

const NEXTMOE_API_KEY = (process.env.NEXTMOE_API_KEY ?? "").trim();
const VNDB_API_TOKEN = (process.env.VNDB_API_TOKEN ?? "").trim();
const BANGUMI_ACCESS_TOKEN = (process.env.BANGUMI_ACCESS_TOKEN ?? "").trim();
const BANGUMI_USER_AGENT =
  (process.env.BANGUMI_USER_AGENT ?? "").trim() ||
  "saya/moonpsalms-go-importer/0.1 (https://github.com/saya/moonpsalms-go)";

const VNDB_FIELDS = [
  "id",
  "title",
  "alttitle",
  "titles{lang,title,latin,official,main}",
  "olang",
  "released",
  "developers{id,name,original}",
].join(",");

function sleep(ms) {
  return ms > 0 ? new Promise((r) => setTimeout(r, ms)) : Promise.resolve();
}

function makeLimiter(minIntervalMs) {
  let last = 0;
  return async () => {
    const now = Date.now();
    const wait = last + minIntervalMs - now;
    if (wait > 0) await sleep(wait);
    last = Date.now();
  };
}

// NextMoe 带密钥实测配额为 600 req/min -> 140ms 间隔 (~428 req/min，留足余量)
const waitNextMoe = makeLimiter(NEXTMOE_API_KEY ? 140 : 1400);
const waitVndb = makeLimiter(450);
const waitBangumi = makeLimiter(650);

function cachePath(ns, key) {
  const hash = crypto.createHash("sha1").update(`${ns}:${key}`).digest("hex");
  return path.join(CACHE_DIR, `${ns}_${hash}.json`);
}

async function readCache(p) {
  if (!existsSync(p)) return null;
  try {
    return JSON.parse(await fs.readFile(p, "utf8"));
  } catch {
    return null;
  }
}

async function writeCache(p, data) {
  await fs.mkdir(path.dirname(p), { recursive: true });
  const tmp = `${p}.${process.pid}.${Date.now()}.tmp`;
  await fs.writeFile(tmp, `${JSON.stringify(data)}\n`, "utf8");
  await fs.rename(tmp, p);
}

async function fetchJson(url, options, limiter, maxRetries = 3) {
  let attempt = 0;
  while (true) {
    await limiter();
    try {
      const res = await fetch(url, { ...options, signal: AbortSignal.timeout(25_000) });
      if ((res.status === 429 || res.status >= 500) && attempt < maxRetries) {
        const retrySec = Number(res.headers.get("retry-after")) || (attempt + 1) * 3;
        await sleep(Math.min(retrySec * 1000 + 300, 35_000));
        attempt += 1;
        continue;
      }
      const text = await res.text();
      let body = null;
      try {
        body = JSON.parse(text);
      } catch {
        body = { _raw: text.slice(0, 300) };
      }
      return { status: res.status, ok: res.ok, body };
    } catch (err) {
      if (attempt < maxRetries) {
        await sleep((attempt + 1) * 2000);
        attempt += 1;
        continue;
      }
      return { status: 0, ok: false, body: { error: err.message } };
    }
  }
}

function nextmoeHeaders() {
  const h = { Accept: "application/json" };
  if (NEXTMOE_API_KEY) h.Authorization = `Bearer ${NEXTMOE_API_KEY}`;
  return h;
}

function vndbHeaders() {
  const h = { "Content-Type": "application/json", Accept: "application/json" };
  if (VNDB_API_TOKEN) h.Authorization = `Token ${VNDB_API_TOKEN}`;
  return h;
}

function bangumiHeaders(hasJson = false) {
  const h = { Accept: "application/json", "User-Agent": BANGUMI_USER_AGENT };
  if (hasJson) h["Content-Type"] = "application/json";
  if (BANGUMI_ACCESS_TOKEN) h.Authorization = `Bearer ${BANGUMI_ACCESS_TOKEN}`;
  return h;
}

function norm(s) {
  if (!s) return "";
  return String(s)
    .normalize("NFKC")
    .toLowerCase()
    .replace(/[\s\-–—~～・･:：;；!！?？'"‘’“”`´,，.。/／\\|｜*＊☆★♡♥♪♫×§()（）[\]【】{}<>《》「」『』]/g, "");
}

function titleMatchScore(queryStr, candidateStrings) {
  const nq = norm(queryStr);
  if (!nq) return 0;
  let best = 0;
  for (const c of candidateStrings) {
    const nc = norm(c);
    if (!nc) continue;
    if (nq === nc) return 1.0;
    if (nc.includes(nq) || nq.includes(nc)) {
      const ratio = Math.min(nq.length, nc.length) / Math.max(nq.length, nc.length);
      best = Math.max(best, 0.65 + 0.3 * ratio);
    }
  }
  return best;
}

function extractNextMoeTitles(item) {
  const set = new Set();
  if (item.display_name) set.add(item.display_name);
  for (const k of ["ja", "zh-Hans", "zh-Hant", "en"]) {
    if (item.localized?.[k]?.value) set.add(item.localized[k].value);
  }
  for (const t of item.titles ?? []) {
    if (t?.value) set.add(t.value);
    if (t?.title) set.add(t.title);
  }
  return [...set];
}

function pickBestNextMoe(items, queries, brandRaw, releaseDate) {
  if (!Array.isArray(items) || items.length === 0) return null;
  let bestItem = null;
  let bestScore = -1;
  const nBrand = norm(brandRaw);
  const year = releaseDate ? releaseDate.slice(0, 4) : null;

  for (const item of items) {
    const titles = extractNextMoeTitles(item);
    let tScore = 0;
    for (const q of queries) {
      tScore = Math.max(tScore, titleMatchScore(q, titles));
    }
    let bScore = 0;
    if (nBrand) {
      for (const c of item.companies ?? []) {
        const names = [c.display_name, c.localized?.ja?.value, c.localized?.["zh-Hans"]?.value, c.localized?.en?.value];
        if (names.some((n) => norm(n) && (norm(n).includes(nBrand) || nBrand.includes(norm(n))))) {
          bScore = 0.2;
          break;
        }
      }
    }
    let yScore = 0;
    if (year && item.release_date && item.release_date.startsWith(year)) {
      yScore = 0.1;
    }
    const refBonus = Math.min((item.refs?.length ?? 0) * 0.015, 0.08);
    const total = tScore + bScore + yScore + refBonus;
    if (total > bestScore) {
      bestScore = total;
      bestItem = { item, titleScore: tScore, totalScore: total, titles };
    }
  }
  return bestItem;
}

async function nextmoeBatchRefs(vndbIds) {
  const map = new Map();
  const unique = [...new Set(vndbIds.map((x) => x.toLowerCase()))].sort();
  for (let i = 0; i < unique.length; i += 80) {
    const chunk = unique.slice(i, i + 80);
    const refsParam = chunk.map((id) => `vndb:${id}`).join(",");
    const cp = cachePath("nm_refs", refsParam);
    let res = await readCache(cp);
    if (!res) {
      const url = `${NEXTMOE_BASE}/v2/catalog/works?refs=${encodeURIComponent(refsParam)}&nsfw=true&view=full`;
      res = await fetchJson(url, { method: "GET", headers: nextmoeHeaders() }, waitNextMoe);
      if (res.ok) await writeCache(cp, res);
    }
    if (res.ok) {
      for (const item of res.body?.items ?? []) {
        for (const r of item.refs ?? []) {
          if (r.source === "vndb" && /^v\d+$/i.test(r.external_id)) {
            map.set(r.external_id.toLowerCase(), item);
          }
        }
      }
    }
  }
  return map;
}

async function nextmoeSearch(q) {
  const key = q.trim();
  if (!key) return { ok: false, status: 0, body: null };
  const cp = cachePath("nm_q", key.toLowerCase());
  let res = await readCache(cp);
  if (!res) {
    const url = `${NEXTMOE_BASE}/v2/catalog/works?q=${encodeURIComponent(key)}&nsfw=true&view=full&limit=5`;
    res = await fetchJson(url, { method: "GET", headers: nextmoeHeaders() }, waitNextMoe);
    if (res.ok) await writeCache(cp, res);
  }
  return res;
}

async function vndbBatchByIds(vndbIds) {
  const map = new Map();
  const unique = [...new Set(vndbIds.map((x) => x.toLowerCase()))].sort();
  for (let i = 0; i < unique.length; i += 80) {
    const chunk = unique.slice(i, i + 80);
    const cp = cachePath("vndb_ids", chunk.join(","));
    let res = await readCache(cp);
    if (!res) {
      const filters = chunk.length === 1 ? ["id", "=", chunk[0]] : ["or", ...chunk.map((id) => ["id", "=", id])];
      res = await fetchJson(
        VNDB_VN_URL,
        {
          method: "POST",
          headers: vndbHeaders(),
          body: JSON.stringify({ filters, fields: VNDB_FIELDS, results: chunk.length }),
        },
        waitVndb,
      );
      if (res.ok) await writeCache(cp, res);
    }
    if (res.ok) {
      for (const vn of res.body?.results ?? []) {
        map.set(vn.id.toLowerCase(), vn);
      }
    }
  }
  return map;
}

async function vndbSearch(q) {
  const key = q.trim();
  if (!key) return { ok: false, status: 0, body: null };
  const cp = cachePath("vndb_q", key.toLowerCase());
  let res = await readCache(cp);
  if (!res) {
    res = await fetchJson(
      VNDB_VN_URL,
      {
        method: "POST",
        headers: vndbHeaders(),
        body: JSON.stringify({
          filters: ["search", "=", key],
          fields: VNDB_FIELDS,
          sort: "searchrank",
          results: 5,
        }),
      },
      waitVndb,
    );
    if (res.ok) await writeCache(cp, res);
  }
  return res;
}

async function bangumiGetSubject(subjectId) {
  const cp = cachePath("bgm_sub", String(subjectId));
  let res = await readCache(cp);
  if (!res) {
    const url = `${BANGUMI_BASE}/v0/subjects/${encodeURIComponent(String(subjectId))}`;
    res = await fetchJson(url, { method: "GET", headers: bangumiHeaders(false) }, waitBangumi);
    if (res.ok || res.status === 404) await writeCache(cp, res);
  }
  return res;
}

async function bangumiSearchGame(q) {
  const key = q.trim();
  if (!key) return { ok: false, status: 0, body: null };
  const cp = cachePath("bgm_q", key.toLowerCase());
  let res = await readCache(cp);
  if (!res) {
    const url = `${BANGUMI_BASE}/v0/search/subjects?limit=5`;
    res = await fetchJson(
      url,
      {
        method: "POST",
        headers: bangumiHeaders(true),
        body: JSON.stringify({ keyword: key, sort: "match", filter: { type: [4] } }),
      },
      waitBangumi,
    );
    if (res.ok) await writeCache(cp, res);
  }
  return res;
}

function summarizeNextMoe(item) {
  if (!item) return null;
  const refs = {};
  for (const r of item.refs ?? []) {
    if (!refs[r.source]) refs[r.source] = [];
    refs[r.source].push(r.external_id);
  }
  return {
    id: item.id,
    display_name: item.display_name,
    ja: item.localized?.ja?.value ?? null,
    zh: item.localized?.["zh-Hans"]?.value ?? null,
    en: item.localized?.en?.value ?? null,
    release_date: item.release_date ?? null,
    companies: (item.companies ?? []).map((c) => c.display_name),
    refs,
  };
}

function summarizeVndb(vn) {
  if (!vn) return null;
  const ja = (vn.titles ?? []).find((t) => t.lang === "ja")?.title ?? vn.alttitle ?? null;
  const en = (vn.titles ?? []).find((t) => t.lang === "en" && t.official)?.title ?? (vn.titles ?? []).find((t) => t.lang === "en")?.title ?? null;
  const zh = (vn.titles ?? []).find((t) => t.lang === "zh-Hans" || t.lang === "zh-Hant")?.title ?? null;
  return {
    id: vn.id,
    title: vn.title,
    alttitle: vn.alttitle ?? null,
    olang: vn.olang ?? null,
    ja,
    en,
    zh,
    released: vn.released ?? null,
    developers: (vn.developers ?? []).map((d) => d.original || d.name),
  };
}

function summarizeBgm(sub) {
  if (!sub) return null;
  return {
    id: sub.id,
    name: sub.name,
    name_cn: sub.name_cn || null,
    date: sub.date || null,
    nsfw: sub.nsfw ?? null,
  };
}

function buildQueries(u) {
  const list = [u.title_ja, u.title_primary, u.title_zh, u.title_en].filter(Boolean);
  const out = [];
  for (const t of list) {
    const c = t.replace(/\u3000/g, " ").replace(/\s+/g, " ").trim();
    if (c) out.push(c);
  }
  return [...new Set(out)];
}

async function main() {
  console.log("API Auth status (booleans only):", {
    nextmoe_auth: Boolean(NEXTMOE_API_KEY),
    vndb_auth: Boolean(VNDB_API_TOKEN),
    bangumi_auth: Boolean(BANGUMI_ACCESS_TOKEN),
    scope: values.scope,
  });

  const parsedMap = new Map(
    (await fs.readFile(PARSED_JSONL, "utf8"))
      .trim()
      .split("\n")
      .map((l) => {
        const o = JSON.parse(l);
        return [o.unit_id, o];
      }),
  );

  const changesMap = new Map(
    (await fs.readFile(path.join(AUDIT_DIR, "applied_changes.jsonl"), "utf8"))
      .trim()
      .split("\n")
      .filter(Boolean)
      .map((l) => {
        const o = JSON.parse(l);
        return [o.unit_id, o];
      }),
  );

  // Collect all 873 audited units or only the 451 changed ones
  const auditedIds = [];
  for (let b = 1; b <= 4; b++) {
    const lines = (await fs.readFile(path.join(AUDIT_DIR, `batch_${b}.patch.jsonl`), "utf8"))
      .trim()
      .split("\n")
      .filter(Boolean)
      .map(JSON.parse);
    for (const p of lines) {
      if (values.scope === "all" || changesMap.has(p.unit_id) || p.action !== "ok") {
        auditedIds.push({ unit_id: p.unit_id, batch: b, audit: p });
      }
    }
  }

  console.log(`Target records to verify: ${auditedIds.length}`);

  // Step 1: Batch fetch NextMoe & VNDB for all records with vndb_id
  const knownVndbIds = auditedIds
    .map((x) => parsedMap.get(x.unit_id)?.vndb_id)
    .filter((id) => typeof id === "string" && /^v\d+$/i.test(id));
  const nmByVndb = await nextmoeBatchRefs(knownVndbIds);
  const vndbById = await vndbBatchByIds(knownVndbIds);
  console.log(`Batch prefetched: NextMoe=${nmByVndb.size}/${new Set(knownVndbIds).size}, VNDB=${vndbById.size}/${new Set(knownVndbIds).size}`);

  const results = [];
  let doneCount = 0;

  for (const entry of auditedIds) {
    const u = parsedMap.get(entry.unit_id);
    const ch = changesMap.get(entry.unit_id) ?? null;
    const queries = buildQueries(u);

    // --- NextMoe verification ---
    let nmMatch = null;
    let nmSource = "miss";
    if (u.vndb_id && nmByVndb.has(u.vndb_id.toLowerCase())) {
      const item = nmByVndb.get(u.vndb_id.toLowerCase());
      const titles = extractNextMoeTitles(item);
      const tScore = Math.max(...queries.map((q) => titleMatchScore(q, titles)), 0);
      nmMatch = { item, titleScore: tScore, totalScore: tScore + 0.3, titles };
      nmSource = "refs_vndb";
    } else {
      for (const q of queries) {
        const res = await nextmoeSearch(q);
        if (res.ok && (res.body?.items?.length ?? 0) > 0) {
          const cand = pickBestNextMoe(res.body.items, queries, u.brand_raw, u.release_date);
          if (cand && (!nmMatch || cand.totalScore > nmMatch.totalScore)) {
            nmMatch = cand;
            nmSource = `search:${q}`;
          }
          if (nmMatch && nmMatch.titleScore >= 0.9) break;
        }
      }
    }

    const nmHit = Boolean(nmMatch && nmMatch.titleScore >= 0.65);

    // --- VNDB verification (for known vndb_id, NextMoe misses/low-score, uncertain, or changed non-latin-only fixes) ---
    let vnObj = null;
    let vnSource = "skipped";
    const needVndb =
      Boolean(u.vndb_id) ||
      !nmHit ||
      entry.audit.action === "uncertain" ||
      (ch && ["fragment_en_from_ja", "fragment_en_from_zh", "bilingual_split_error", "dirty_or_truncated_title", "other_title_error"].includes(ch.issue_type));

    if (needVndb) {
      const nmVndbRef = nmMatch?.item?.refs?.find((r) => r.source === "vndb")?.external_id?.toLowerCase();
      if (u.vndb_id && vndbById.has(u.vndb_id.toLowerCase())) {
        vnObj = vndbById.get(u.vndb_id.toLowerCase());
        vnSource = "id_batch";
      } else if (nmVndbRef && vndbById.has(nmVndbRef)) {
        vnObj = vndbById.get(nmVndbRef);
        vnSource = "nextmoe_ref_cached";
      } else {
        for (const q of queries.slice(0, 2)) {
          const res = await vndbSearch(q);
          if (res.ok && (res.body?.results?.length ?? 0) > 0) {
            let bestVn = null;
            let bestScore = -1;
            for (const vn of res.body.results) {
              const vTitles = [vn.title, vn.alttitle, ...(vn.titles ?? []).map((t) => t.title)].filter(Boolean);
              const sc = Math.max(...queries.map((qq) => titleMatchScore(qq, vTitles)), 0);
              if (sc > bestScore) {
                bestScore = sc;
                bestVn = { vn, score: sc };
              }
            }
            if (bestVn && bestVn.score >= 0.65) {
              vnObj = bestVn.vn;
              vnSource = `search:${q}`;
              break;
            }
          }
        }
        if (!vnObj) vnSource = "miss";
      }
    }

    // --- Bangumi verification (when NextMoe+VNDB both missed, OR uncertain, OR via NextMoe bangumi ref for sample/dirty/fragment) ---
    let bgmObj = null;
    let bgmSource = "skipped";
    const nmBgmRef = nmMatch?.item?.refs?.find((r) => r.source === "bangumi")?.external_id;
    const needBgm =
      BANGUMI_ACCESS_TOKEN &&
      ((!nmHit && !vnObj) ||
        entry.audit.action === "uncertain" ||
        (ch && ["fragment_en_from_zh", "bilingual_split_error", "dirty_or_truncated_title", "other_title_error"].includes(ch.issue_type)));

    if (needBgm) {
      if (nmBgmRef && nmHit) {
        const res = await bangumiGetSubject(nmBgmRef);
        if (res.ok && res.body?.id) {
          bgmObj = res.body;
          bgmSource = "ref_id";
        }
      } else {
        for (const q of queries.slice(0, 2)) {
          const res = await bangumiSearchGame(q);
          if (res.ok && (res.body?.data?.length ?? 0) > 0) {
            let bestSub = null;
            let bestScore = -1;
            for (const sub of res.body.data) {
              const sTitles = [sub.name, sub.name_cn].filter(Boolean);
              const sc = Math.max(...queries.map((qq) => titleMatchScore(qq, sTitles)), 0);
              if (sc > bestScore) {
                bestScore = sc;
                bestSub = { sub, score: sc };
              }
            }
            if (bestSub && bestSub.score >= 0.65) {
              bgmObj = bestSub.sub;
              bgmSource = `search:${q}`;
              break;
            }
          }
        }
        if (!bgmObj) bgmSource = "miss";
      }
    }

    // --- A/B check for old broken title_en (on fragment_en_from_ja / fragment_en_from_zh / bilingual_split_error) ---
    let abOldEnScore = null;
    let abOldEnHitTitle = null;
    if (
      ch &&
      ["fragment_en_from_ja", "fragment_en_from_zh"].includes(ch.issue_type) &&
      ch.before.title_en &&
      !u.title_en &&
      nmMatch?.item
    ) {
      const oldEn = ch.before.title_en;
      const oldRes = await nextmoeSearch(oldEn);
      const top = oldRes.ok ? oldRes.body?.items?.[0] : null;
      abOldEnHitTitle = top?.display_name ?? null;
      abOldEnScore = top && top.id === nmMatch.item.id ? 1 : 0;
    }

    // --- Discrepancy flags ---
    const flags = [];
    const verified = nmHit || Boolean(vnObj) || Boolean(bgmObj);
    if (!verified) flags.push("NO_API_MATCH");

    // Check if an "ok" record with only title_en is ACTUALLY a Japanese Latin original according to VNDB/NextMoe!
    if (entry.audit.action === "ok" && u.title_en && !u.title_ja && !u.title_zh) {
      const officialJa = nmMatch?.item?.localized?.ja?.value ?? vnObj?.alttitle ?? null;
      if (officialJa && norm(officialJa) === norm(u.title_en) && !/[\u3040-\u30ff\u4e00-\u9fff]/.test(officialJa)) {
        flags.push("API_SAYS_JP_ORIGINAL_LATIN");
      }
    }
    // Check if our jp_original_latin_title fix set title_ja, yet API says official Japanese title has Japanese kana/kanji (meaning filename was actually an English/romaji release title!)
    if (ch && ch.issue_type === "jp_original_latin_title" && u.title_ja && !/[\u3040-\u30ff\u4e00-\u9fff]/.test(u.title_ja)) {
      const officialJa = nmMatch?.item?.localized?.ja?.value ?? (vnObj?.titles ?? []).find((t) => t.lang === "ja")?.title ?? vnObj?.alttitle ?? null;
      if (officialJa && /[\u3040-\u30ff\u4e00-\u9fff]/.test(officialJa) && norm(officialJa) !== norm(u.title_ja)) {
        flags.push("API_SAYS_JA_HAS_CJK_NOT_LATIN");
      }
    }
    // Check if fragment_en was cleared, yet API actually has that exact string as official en title!
    if (ch && ["fragment_en_from_ja", "fragment_en_from_zh"].includes(ch.issue_type) && ch.before.title_en && !u.title_en) {
      const apiEn = nmMatch?.item?.localized?.en?.value ?? (vnObj?.titles ?? []).find((t) => t.lang === "en")?.title ?? null;
      if (apiEn && norm(apiEn) === norm(ch.before.title_en)) {
        flags.push("API_EXACT_MATCH_CLEARED_EN");
      }
    }

    results.push({
      unit_id: u.unit_id,
      batch: entry.batch,
      audit_action: entry.audit.action,
      issue_type: entry.audit.issue_type,
      changed: Boolean(ch),
      file_name: u.files?.[0]?.name ?? null,
      brand_raw: u.brand_raw,
      platform_or_source: u.platform_or_source,
      before: ch?.before ?? null,
      after: {
        title_primary: u.title_primary,
        title_ja: u.title_ja,
        title_zh: u.title_zh,
        title_en: u.title_en,
        vndb_id: u.vndb_id,
        resource_role: u.resource_role,
        needs_review: u.needs_review,
      },
      verified,
      flags,
      ab_old_en_same_work: abOldEnScore,
      ab_old_en_top_hit: abOldEnHitTitle,
      nextmoe: {
        source: nmSource,
        hit: nmHit,
        title_score: nmMatch ? Number(nmMatch.titleScore.toFixed(3)) : 0,
        item: summarizeNextMoe(nmMatch?.item),
      },
      vndb: {
        source: vnSource,
        hit: Boolean(vnObj),
        item: summarizeVndb(vnObj),
      },
      bangumi: {
        source: bgmSource,
        hit: Boolean(bgmObj),
        item: summarizeBgm(bgmObj),
      },
    });

    doneCount += 1;
    if (doneCount % 100 === 0 || doneCount === auditedIds.length) {
      console.log(`Progress: ${doneCount}/${auditedIds.length}`);
    }
  }

  await fs.writeFile(
    path.join(AUDIT_DIR, "api_verify_results.jsonl"),
    `${results.map((r) => JSON.stringify(r)).join("\n")}\n`,
    "utf8",
  );

  // Build summary
  const summary = {
    total_verified_scope: results.length,
    verified_any: results.filter((r) => r.verified).length,
    nextmoe_hit: results.filter((r) => r.nextmoe.hit).length,
    vndb_hit: results.filter((r) => r.vndb.hit).length,
    bangumi_hit: results.filter((r) => r.bangumi.hit).length,
    changed_total: results.filter((r) => r.changed).length,
    changed_verified: results.filter((r) => r.changed && r.verified).length,
    ab_fragment_tested: results.filter((r) => r.ab_old_en_same_work !== null).length,
    ab_old_en_missed_or_wrong_work: results.filter((r) => r.ab_old_en_same_work === 0).length,
    ab_old_en_matched_same_work: results.filter((r) => r.ab_old_en_same_work === 1).length,
    flag_counts: {},
  };

  for (const r of results) {
    for (const f of r.flags) {
      summary.flag_counts[f] = (summary.flag_counts[f] || 0) + 1;
    }
  }

  await fs.writeFile(
    path.join(AUDIT_DIR, "api_verify_summary.json"),
    `${JSON.stringify(summary, null, 2)}\n`,
    "utf8",
  );
  console.log("\n=== API VERIFICATION SUMMARY ===");
  console.log(JSON.stringify(summary, null, 2));
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
