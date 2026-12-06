#!/usr/bin/env node

/**
 * 多源游戏元数据获取实测脚本（优先级：NextMoe > VNDB > Bangumi）
 *
 * 用途：
 * 1. 按 OpenList 8 类文件命名规则（R1~R8）抽取 25 条代表性样本执行实测；
 * 2. 验证 NextMoe (/v2/catalog/works)、VNDB (/kana/vn) 与 Bangumi (/v0) 的命中率、
 *    跨源外部 ID (refs) 反查能力、返回字段完整度及匿名/鉴权差异；
 * 3. 输出结构化结果至 data/metadata_api_test/summary.json 与 report.md。
 *
 * 环境变量（均可选，未配置时走公开匿名模式）：
 * - NEXTMOE_API_KEY       NextMoe 应用密钥（nmk_live_... 或 nmk_test_...）
 * - VNDB_API_TOKEN        VNDB Token（公开查询非必需，仅私有列表需要）
 * - BANGUMI_ACCESS_TOKEN  Bangumi Personal Access Token（解锁 R18 条目检索与详情必需）
 * - BANGUMI_USER_AGENT    Bangumi 请求要求的规范 User-Agent
 *
 * 运行示例：
 *   node scripts/test-metadata-sources.mjs
 *   node --env-file-if-exists=.env scripts/test-metadata-sources.mjs
 */

import crypto from "node:crypto";
import { existsSync } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";

const PARSED_JSONL = "data/openlist_parsed.jsonl";
const OUT_DIR = "data/metadata_api_test";
const CACHE_DIR = path.join(OUT_DIR, "cache");

const NEXTMOE_BASE = "https://api.nextmoe.dev";
const VNDB_VN_URL = "https://api.vndb.org/kana/vn";
const BANGUMI_BASE = "https://api.bgm.tv";

const NEXTMOE_API_KEY = (process.env.NEXTMOE_API_KEY ?? "").trim();
const VNDB_API_TOKEN = (process.env.VNDB_API_TOKEN ?? "").trim();
const BANGUMI_ACCESS_TOKEN = (process.env.BANGUMI_ACCESS_TOKEN ?? "").trim();
const BANGUMI_USER_AGENT =
  (process.env.BANGUMI_USER_AGENT ?? "").trim() ||
  "saya/moonpsalms-go-importer/0.1 (https://github.com/saya/moonpsalms-go)";

// 覆盖 R1~R8 全部 8 类命名规则的 25 条典型样本
const SAMPLE_SPECS = [
  // R1_DATE_BRAND_STD
  { unit_id: "U0001", note: "R1 日文名+完全版后缀（商业/同人PC）" },
  { unit_id: "U0006", note: "R1 标准商业 Galgame 日文原名" },
  { unit_id: "U0011", note: "R1 DLsite 同人游戏日文名" },
  { unit_id: "U0008", note: "R1 Steam 中文名作品" },
  { unit_id: "U0010", note: "R1 Steam 英文发行名（代理商 PlayMeow）" },
  { unit_id: "U0048", note: "R1 商业作 Mini After Story (DLC/FD)" },
  // R2_PREFIX_TAG_DATE_BRAND
  { unit_id: "U0457", note: "R2 (同人ゲーム) 前缀 + 日文原名" },
  { unit_id: "U0484", note: "R2 (18禁ゲーム) 前缀 + 英文主标题商业老作" },
  { unit_id: "U0497", note: "R2 (一般ゲーム) 全年龄新作（对照 Bangumi 匿名可见性）" },
  // R3_DATE_BRAND_DUAL_TITLE
  { unit_id: "U0737", note: "R3 日中双语连写 + 文件名自带 [v466]" },
  { unit_id: "U0748", note: "R3 日中双语热门新作 + 文件名自带 [v40520]" },
  { unit_id: "U0239", note: "R3 外文+中文双语连写（Kagura Games 代理，无 vID）" },
  { unit_id: "U0508", note: "R3 中前日后双语且标题内部含空格" },
  // R4_BRAND_NO_DATE
  { unit_id: "U0630", note: "R4 无日期 + 全角空格日文标题（花吻系列）" },
  { unit_id: "U0631", note: "R4 无日期 + 全角空格日文标题（花吻系列2）" },
  // R5_DIR_CONTEXT_SUBFILE
  { unit_id: "U0330", note: "R5 父目录短标题 ONE（同名重制版高歧义）" },
  { unit_id: "U0332", note: "R5 父目录中文译名 + 子文件英文连写包名" },
  { unit_id: "U0334", note: "R5 父目录仅中文译名 + 子文件英文驼峰包名" },
  // R6_PLAIN_TITLE_ONLY
  { unit_id: "U0337", note: "R6 纯标题分卷 + 目录提供日文原名" },
  { unit_id: "U0359", note: "R6 纯中文译名 + 重制版后缀" },
  { unit_id: "U0512", note: "R6 纯英文短名标点差异（Monkeys!! vs Monkeys!¡）+ v31262" },
  // R7_COLLECTION_PACK
  { unit_id: "U0594", note: "R7 多部作品打包合集（兰斯2集锦）" },
  { unit_id: "U0975", note: "R7 Steam 1+2 合集包（Eden's Ritter 1-2）" },
  // R8_ANOMALY
  { unit_id: "U0802", note: "R8 日期左括号残缺异常 + 自带 [v55843]" },
  { unit_id: "U1771", note: "R8 7位异常日期 + 纯中文译名" },
];

const VNDB_FIELDS = [
  "id",
  "title",
  "alttitle",
  "titles{lang,title,latin,official,main}",
  "olang",
  "released",
  "description",
  "rating",
  "votecount",
  "image{id,url,dims,sexual,violence}",
  "developers{id,name,original}",
].join(",");

function sleep(ms) {
  return ms > 0 ? new Promise((resolve) => setTimeout(resolve, ms)) : Promise.resolve();
}

function makeLimiter(minIntervalMs) {
  let lastTime = 0;
  return async () => {
    const now = Date.now();
    const wait = lastTime + minIntervalMs - now;
    if (wait > 0) {
      await sleep(wait);
    }
    lastTime = Date.now();
  };
}

// 匿名限流 30/min -> 2300ms 间隔；带 nmk_ 密钥 60/min -> 1100ms 间隔
const waitNextMoe = makeLimiter(NEXTMOE_API_KEY ? 1100 : 2300);
const waitVndb = makeLimiter(450);
const waitBangumi = makeLimiter(700);

function cachePath(namespace, rawKey) {
  const hash = crypto.createHash("sha1").update(`${namespace}:${rawKey}`).digest("hex");
  return path.join(CACHE_DIR, `${namespace}_${hash}.json`);
}

async function readCache(filePath) {
  if (!existsSync(filePath)) return null;
  try {
    return JSON.parse(await fs.readFile(filePath, "utf8"));
  } catch {
    return null;
  }
}

async function writeCache(filePath, payload) {
  await fs.mkdir(path.dirname(filePath), { recursive: true });
  const tmp = `${filePath}.${process.pid}.${Date.now()}.tmp`;
  await fs.writeFile(tmp, `${JSON.stringify(payload, null, 2)}\n`, "utf8");
  await fs.rename(tmp, filePath);
}

async function fetchJsonWithRetry(url, options, limiter, maxRetries = 2) {
  let attempt = 0;
  while (true) {
    await limiter();
    const res = await fetch(url, {
      ...options,
      signal: AbortSignal.timeout(25_000),
    });
    const rateHeaders = {
      ratelimit: res.headers.get("ratelimit"),
      ratelimit_policy: res.headers.get("ratelimit-policy"),
      retry_after: res.headers.get("retry-after"),
    };
    if (res.status === 429 && attempt < maxRetries) {
      const retrySec = Number(res.headers.get("retry-after")) || 5;
      await sleep(Math.min(retrySec * 1000 + 300, 35_000));
      attempt += 1;
      continue;
    }
    const text = await res.text();
    let body = null;
    try {
      body = JSON.parse(text);
    } catch {
      body = { _raw_text: text.slice(0, 500) };
    }
    return { status: res.status, ok: res.ok, headers: rateHeaders, body };
  }
}

function nextmoeHeaders() {
  const headers = { Accept: "application/json" };
  if (NEXTMOE_API_KEY) {
    headers.Authorization = `Bearer ${NEXTMOE_API_KEY}`;
  }
  return headers;
}

function vndbHeaders() {
  const headers = {
    "Content-Type": "application/json",
    Accept: "application/json",
  };
  if (VNDB_API_TOKEN) {
    headers.Authorization = `Token ${VNDB_API_TOKEN}`;
  }
  return headers;
}

function bangumiHeaders(hasJsonBody = false) {
  const headers = {
    Accept: "application/json",
    "User-Agent": BANGUMI_USER_AGENT,
  };
  if (hasJsonBody) {
    headers["Content-Type"] = "application/json";
  }
  if (BANGUMI_ACCESS_TOKEN) {
    headers.Authorization = `Bearer ${BANGUMI_ACCESS_TOKEN}`;
  }
  return headers;
}

async function nextmoeBatchByVndbRefs(vndbIds) {
  if (vndbIds.length === 0) return { map: new Map(), error: null, rateHeaders: null };
  const authTag = NEXTMOE_API_KEY ? "auth" : "anon";
  const sorted = [...new Set(vndbIds.map((x) => x.toLowerCase()))].sort();
  const refsParam = sorted.map((id) => `vndb:${id}`).join(",");
  const cPath = cachePath(`nextmoe_refs_${authTag}`, refsParam);
  let res = await readCache(cPath);
  if (!res) {
    const url = `${NEXTMOE_BASE}/v2/catalog/works?refs=${encodeURIComponent(refsParam)}&nsfw=true&view=full`;
    res = await fetchJsonWithRetry(url, { method: "GET", headers: nextmoeHeaders() }, waitNextMoe);
    if (res.ok) await writeCache(cPath, res);
  }
  const map = new Map();
  if (!res.ok) {
    return {
      map,
      rateHeaders: res.headers ?? null,
      error: { status: res.status, code: res.body?.code ?? res.body?.title ?? "HTTP_ERROR" },
    };
  }
  for (const item of res.body?.items ?? []) {
    for (const ref of item.refs ?? []) {
      if (ref.source === "vndb" && /^v\d+$/i.test(ref.external_id)) {
        map.set(ref.external_id.toLowerCase(), { item, rateHeaders: res.headers });
      }
    }
  }
  return { map, error: null, rateHeaders: res.headers ?? null };
}

async function nextmoeSearchWork(query) {
  const authTag = NEXTMOE_API_KEY ? "auth" : "anon";
  const q = query.trim();
  const cPath = cachePath(`nextmoe_q_${authTag}`, q.toLowerCase());
  let res = await readCache(cPath);
  if (!res) {
    const url = `${NEXTMOE_BASE}/v2/catalog/works?q=${encodeURIComponent(q)}&nsfw=true&view=full&limit=5`;
    res = await fetchJsonWithRetry(url, { method: "GET", headers: nextmoeHeaders() }, waitNextMoe);
    if (res.ok) await writeCache(cPath, res);
  }
  return res;
}

async function vndbById(vndbId) {
  const id = vndbId.toLowerCase();
  const cPath = cachePath("vndb_id", id);
  let res = await readCache(cPath);
  if (!res) {
    res = await fetchJsonWithRetry(
      VNDB_VN_URL,
      {
        method: "POST",
        headers: vndbHeaders(),
        body: JSON.stringify({ filters: ["id", "=", id], fields: VNDB_FIELDS, results: 1 }),
      },
      waitVndb,
    );
    if (res.ok) await writeCache(cPath, res);
  }
  return res;
}

async function vndbSearch(query) {
  const q = query.trim();
  const cPath = cachePath("vndb_q_sr", q.toLowerCase());
  let res = await readCache(cPath);
  if (!res) {
    res = await fetchJsonWithRetry(
      VNDB_VN_URL,
      {
        method: "POST",
        headers: vndbHeaders(),
        body: JSON.stringify({
          filters: ["search", "=", q],
          fields: VNDB_FIELDS,
          sort: "searchrank",
          results: 5,
        }),
      },
      waitVndb,
    );
    if (res.ok) await writeCache(cPath, res);
  }
  return res;
}

async function bangumiGetSubject(subjectId) {
  const authTag = BANGUMI_ACCESS_TOKEN ? "auth" : "anon";
  const cPath = cachePath(`bgm_subject_${authTag}`, String(subjectId));
  let res = await readCache(cPath);
  if (!res) {
    const url = `${BANGUMI_BASE}/v0/subjects/${encodeURIComponent(String(subjectId))}`;
    res = await fetchJsonWithRetry(url, { method: "GET", headers: bangumiHeaders(false) }, waitBangumi);
    if (res.ok || res.status === 404) await writeCache(cPath, res);
  }
  return res;
}

async function bangumiSearchGame(keyword) {
  const authTag = BANGUMI_ACCESS_TOKEN ? "auth" : "anon";
  const q = keyword.trim();
  const cPath = cachePath(`bgm_search_${authTag}`, q.toLowerCase());
  let res = await readCache(cPath);
  if (!res) {
    const url = `${BANGUMI_BASE}/v0/search/subjects?limit=5`;
    const payload = {
      keyword: q,
      sort: "match",
      filter: {
        type: [4], // 4 = Game
      },
    };
    res = await fetchJsonWithRetry(
      url,
      {
        method: "POST",
        headers: bangumiHeaders(true),
        body: JSON.stringify(payload),
      },
      waitBangumi,
    );
    if (res.ok) await writeCache(cPath, res);
  }
  return res;
}

function buildQueryCandidates(unit) {
  const raw = [
    unit.title_ja,
    unit.title_primary,
    unit.title_zh,
    unit.title_en,
  ].filter(Boolean);

  const expanded = [];
  for (const t of raw) {
    const cleaned = t.replace(/\u3000/g, " ").replace(/\s+/g, " ").trim();
    if (cleaned) expanded.push(cleaned);
    // 针对内部异常空格（如 "不 存在的你，和我" / "存在 しないあなた、と私"）补充去空格候选
    if (/[\u3040-\u30ff\u4e00-\u9fff]\s+[\u3040-\u30ff\u4e00-\u9fff]/.test(cleaned)) {
      expanded.push(cleaned.replace(/\s+/g, ""));
    }
    // 针对驼峰英文名（如 AnimalTrailGirlishSquare 2）拆词候选
    if (/^[A-Za-z0-9 ]+$/.test(cleaned) && /[a-z][A-Z]/.test(cleaned)) {
      expanded.push(cleaned.replace(/([a-z])([A-Z])/g, "$1 $2"));
    }
  }
  return [...new Set(expanded)];
}

function summarizeNextMoeItem(item, matchedVia, candidateCount = 1) {
  if (!item) return null;
  const refsBySource = {};
  for (const r of item.refs ?? []) {
    if (!refsBySource[r.source]) refsBySource[r.source] = [];
    refsBySource[r.source].push(r.external_id);
  }
  return {
    matched_via: matchedVia,
    candidate_count: candidateCount,
    catalog_id: item.id,
    medium: item.medium,
    display_name: item.display_name,
    title_zh: item.localized?.["zh-Hans"]?.value ?? null,
    title_ja: item.localized?.ja?.value ?? null,
    title_en: item.localized?.en?.value ?? null,
    content_rating: item.content_rating,
    content_limit: item.content_limit,
    release_date: item.release_date,
    companies: (item.companies ?? []).map((c) => ({
      name: c.display_name,
      zh: c.localized?.["zh-Hans"]?.value ?? null,
      role: c.attribution_role,
    })),
    has_cover: Boolean(item.cover?.url),
    has_cover_sfw: Boolean(item.cover_sfw?.url),
    intro_langs: (item.intros ?? []).map((i) => `${i.lang}(${i.source}${i.is_machine ? ",mt" : ""})`),
    rating_sources: (item.ratings ?? []).map((r) => `${r.source}:${r.score}`),
    tag_count: (item.tags ?? []).length,
    refs: refsBySource,
  };
}

function summarizeVndbItem(vn, matchedVia, candidateCount = 1) {
  if (!vn) return null;
  const titles = vn.titles ?? [];
  const zh = titles.find((t) => t.lang === "zh-Hans" || t.lang === "zh-Hant" || t.lang === "zh")?.title ?? null;
  const ja = titles.find((t) => t.lang === "ja")?.title ?? vn.alttitle ?? null;
  return {
    matched_via: matchedVia,
    candidate_count: candidateCount,
    vndb_id: vn.id,
    title: vn.title,
    title_ja: ja,
    title_zh: zh,
    olang: vn.olang,
    released: vn.released,
    developers: (vn.developers ?? []).map((d) => d.original || d.name),
    has_description: Boolean(vn.description),
    has_image: Boolean(vn.image?.url),
    image_sexual: vn.image?.sexual ?? null,
    rating: vn.rating ?? null,
    votecount: vn.votecount ?? 0,
  };
}

function summarizeBangumiItem(sub, matchedVia, candidateCount = 1) {
  if (!sub) return null;
  return {
    matched_via: matchedVia,
    candidate_count: candidateCount,
    subject_id: sub.id,
    name: sub.name,
    name_cn: sub.name_cn || null,
    date: sub.date || null,
    platform: sub.platform || null,
    nsfw: sub.nsfw,
    has_summary: Boolean(sub.summary),
    has_cover: Boolean(sub.images?.large || sub.images?.common),
    score: sub.rating?.score ?? null,
    tag_count: (sub.tags ?? []).length,
  };
}

async function main() {
  const lines = (await fs.readFile(PARSED_JSONL, "utf8"))
    .trim()
    .split("\n")
    .map((l) => JSON.parse(l));
  const unitMap = new Map(lines.map((u) => [u.unit_id, u]));

  const selected = SAMPLE_SPECS.map((spec) => {
    const unit = unitMap.get(spec.unit_id);
    if (!unit) throw new Error(`找不到样本单元 ${spec.unit_id}`);
    return { ...spec, unit };
  });

  // 1. 先对已知 vndb_id 的样本走 NextMoe 批量反查 (1 次请求)
  const presetVndbIds = selected
    .map((s) => s.unit.vndb_id)
    .filter((id) => typeof id === "string" && /^v\d+$/i.test(id));
  const batchRes = await nextmoeBatchByVndbRefs(presetVndbIds);
  const nextmoeByVndb = batchRes.map;
  const authErrors = [];
  if (batchRes.error) {
    authErrors.push({ platform: "nextmoe_batch_refs", ...batchRes.error });
  }

  const results = [];
  let lastNextMoeRateHeaders = batchRes.rateHeaders;

  for (const { unit_id, note, unit } of selected) {
    const candidates = buildQueryCandidates(unit);
    process.stderr.write(`[测试] ${unit_id} (${unit.naming_rule_id}) ${unit.title_primary} ...\n`);

    // --- Step 1: NextMoe ---
    let nmSummary = null;
    if (unit.vndb_id && nextmoeByVndb.has(unit.vndb_id.toLowerCase())) {
      const hit = nextmoeByVndb.get(unit.vndb_id.toLowerCase());
      lastNextMoeRateHeaders = hit.rateHeaders ?? lastNextMoeRateHeaders;
      nmSummary = summarizeNextMoeItem(hit.item, `ref:vndb:${unit.vndb_id.toLowerCase()}`, 1);
    } else {
      for (const q of candidates) {
        const res = await nextmoeSearchWork(q);
        if (res.headers?.ratelimit) lastNextMoeRateHeaders = res.headers;
        if (!res.ok) {
          if (res.status === 401 || res.status === 403) {
            authErrors.push({ platform: "nextmoe_search", unit_id, status: res.status, code: res.body?.code ?? "AUTH_ERROR" });
          }
          continue;
        }
        const items = res.body?.items ?? [];
        if (items.length > 0) {
          nmSummary = summarizeNextMoeItem(items[0], `search:${q}`, items.length);
          break;
        }
      }
    }

    // 从 NextMoe 反推跨源锚点（若有）
    const crossVndbId =
      unit.vndb_id?.toLowerCase() ??
      nmSummary?.refs?.vndb?.find((id) => /^v\d+$/i.test(id))?.toLowerCase() ??
      null;
    const crossBgmId = nmSummary?.refs?.bangumi?.[0] ?? null;

    // --- Step 2: VNDB ---
    let vndbSummary = null;
    let vndbDirectSearchHit = false;
    // 2a. 若有明确 vndb_id（文件名或 NextMoe 锚点），按 ID 精确拉取
    if (crossVndbId) {
      const res = await vndbById(crossVndbId);
      const vn = res.body?.results?.[0];
      if (vn) {
        const via = unit.vndb_id ? `id:${crossVndbId}(filename)` : `id:${crossVndbId}(via_nextmoe_ref)`;
        vndbSummary = summarizeVndbItem(vn, via, 1);
      }
    }
    // 2b. 同时验证若无 vndb_id 时纯靠候选词能否直接搜到（评估降级兜底能力）
    for (const q of candidates) {
      const res = await vndbSearch(q);
      const list = res.body?.results ?? [];
      if (list.length > 0) {
        vndbDirectSearchHit = true;
        if (!vndbSummary) {
          vndbSummary = summarizeVndbItem(list[0], `search:${q}`, list.length);
        }
        break;
      }
    }

    // --- Step 3: Bangumi ---
    let bgmSummary = null;
    let bgmStatus = "miss";
    if (crossBgmId) {
      const res = await bangumiGetSubject(crossBgmId);
      if (res.ok && res.body?.id) {
        bgmStatus = "hit_via_ref";
        bgmSummary = summarizeBangumiItem(res.body, `id:${crossBgmId}(via_nextmoe_ref)`, 1);
      } else if (res.status === 404) {
        // NextMoe 已确认存在 bangumi ref，匿名返回 404 即典型的 R18 权限拦截
        bgmStatus = BANGUMI_ACCESS_TOKEN ? "not_found_404" : "locked_404_nsfw_no_token";
      } else {
        bgmStatus = `http_${res.status}`;
      }
    }
    if (!bgmSummary) {
      for (const q of candidates) {
        const res = await bangumiSearchGame(q);
        const list = res.body?.data ?? [];
        if (list.length > 0) {
          if (bgmStatus === "miss") bgmStatus = "hit_via_search";
          bgmSummary = summarizeBangumiItem(list[0], `search:${q}`, res.body?.total ?? list.length);
          break;
        }
      }
    }

    // 判定最终主数据源（按优先级 NextMoe > VNDB > Bangumi）
    const primaryResolvedBy = nmSummary
      ? "nextmoe"
      : vndbSummary
        ? "vndb"
        : bgmSummary
          ? "bangumi"
          : "unmatched";

    results.push({
      unit_id,
      naming_rule_id: unit.naming_rule_id,
      resource_role: unit.resource_role,
      sample_note: note,
      raw_filename: unit.files?.[0]?.name ?? "",
      raw_dir: unit.dir,
      extracted: {
        title_primary: unit.title_primary,
        title_ja: unit.title_ja,
        title_zh: unit.title_zh,
        title_en: unit.title_en,
        brand_raw: unit.brand_raw,
        release_date: unit.release_date,
        vndb_id: unit.vndb_id,
      },
      query_candidates: candidates,
      primary_resolved_by: primaryResolvedBy,
      vndb_direct_search_hit: vndbDirectSearchHit,
      bangumi_status: bgmStatus,
      nextmoe: nmSummary,
      vndb: vndbSummary,
      bangumi: bgmSummary,
    });
  }

  const stats = {
    total_samples: results.length,
    auth_mode: {
      nextmoe_authenticated: Boolean(NEXTMOE_API_KEY),
      vndb_authenticated: Boolean(VNDB_API_TOKEN),
      bangumi_authenticated: Boolean(BANGUMI_ACCESS_TOKEN),
      bangumi_user_agent: BANGUMI_USER_AGENT,
    },
    last_nextmoe_rate_headers: lastNextMoeRateHeaders,
    auth_errors: authErrors,
    hit_counts: {
      nextmoe_hit: results.filter((r) => r.nextmoe !== null).length,
      vndb_hit_total: results.filter((r) => r.vndb !== null).length,
      vndb_direct_keyword_hit: results.filter((r) => r.vndb_direct_search_hit).length,
      bangumi_hit_via_ref: results.filter((r) => r.bangumi_status === "hit_via_ref").length,
      bangumi_hit_via_search: results.filter((r) => r.bangumi_status === "hit_via_search").length,
      bangumi_hit_usable: results.filter((r) => r.bangumi !== null && r.bangumi_status !== "locked_404_nsfw_no_token").length,
      bangumi_locked_404_nsfw: results.filter((r) => r.bangumi_status === "locked_404_nsfw_no_token").length,
      bangumi_not_found_404: results.filter((r) => r.bangumi_status === "not_found_404").length,
      waterfall_resolved_total: results.filter((r) => r.primary_resolved_by !== "unmatched").length,
      resolved_by_nextmoe: results.filter((r) => r.primary_resolved_by === "nextmoe").length,
      resolved_by_vndb_fallback: results.filter((r) => r.primary_resolved_by === "vndb").length,
      resolved_by_bangumi_fallback: results.filter((r) => r.primary_resolved_by === "bangumi").length,
      unmatched: results.filter((r) => r.primary_resolved_by === "unmatched").length,
    },
  };

  await fs.mkdir(OUT_DIR, { recursive: true });
  const summaryFile = path.join(OUT_DIR, "summary.json");
  await fs.writeFile(summaryFile, `${JSON.stringify({ stats, results }, null, 2)}\n`, "utf8");

  process.stdout.write(`${JSON.stringify(stats, null, 2)}\n`);
}

main().catch((err) => {
  process.stderr.write(`执行失败: ${err.stack || err.message}\n`);
  process.exitCode = 1;
});
