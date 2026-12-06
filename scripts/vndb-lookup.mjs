#!/usr/bin/env node

/**
 * 受控的 VNDB Kana v2 API 查询与缓存工具。
 *
 * 用途：
 * 1. 供 openlist-preprocess.mjs 批量预拉取文件名已携带的 [v数字] 条目。
 * 2. 供并行识别 Worker 在遇到罗马音/英文包名、双语边界模糊或短标题同名歧义时按需调用。
 *
 * 并发安全设计：
 * - 预拉取字典只读存储于 data/openlist_work/vndb_prefetch.json；
 * - 动态查询按请求哈希独立写入 data/openlist_work/vndb_cache/<sha1>.json（进程级临时文件原子重命名），避免多 Worker 并发写冲突。
 */

import crypto from "node:crypto";
import { existsSync, realpathSync } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

export const DEFAULT_WORK_DIR = "data/openlist_work";
export const VNDB_API_URL = "https://api.vndb.org/kana/vn";
const VNDB_FIELDS =
  "id, title, alttitle, titles.lang, titles.title, titles.latin, titles.official, released, developers.name, developers.original";

function sleep(ms) {
  return ms > 0 ? new Promise((resolve) => setTimeout(resolve, ms)) : Promise.resolve();
}

export function summarizeVnEntry(vn) {
  const titles = Array.isArray(vn?.titles) ? vn.titles : [];
  const jaTitles = [];
  const zhTitles = [];
  const enTitles = [];

  for (const item of titles) {
    if (!item?.title) continue;
    if (item.lang === "ja") {
      jaTitles.push(item.title);
    } else if (
      item.lang === "zh-Hans" ||
      item.lang === "zh-Hant" ||
      item.lang === "zh"
    ) {
      zhTitles.push(item.title);
    } else if (item.lang === "en") {
      enTitles.push(item.title);
    }
  }

  const brands = (Array.isArray(vn?.developers) ? vn.developers : [])
    .map((dev) => dev?.original || dev?.name)
    .filter(Boolean);

  return {
    id: vn.id,
    title: vn.title ?? null,
    alttitle: vn.alttitle ?? null,
    ja_titles: [...new Set(jaTitles)],
    zh_titles: [...new Set(zhTitles)],
    en_titles: [...new Set(enTitles)],
    released: vn.released ?? null,
    brands: [...new Set(brands)],
  };
}

async function writeJsonAtomically(targetPath, data) {
  await fs.mkdir(path.dirname(targetPath), { recursive: true });
  const tmpPath = `${targetPath}.${process.pid}.${Date.now()}.tmp`;
  try {
    await fs.writeFile(tmpPath, `${JSON.stringify(data, null, 2)}\n`, "utf8");
    await fs.rename(tmpPath, targetPath);
  } catch (err) {
    await fs.unlink(tmpPath).catch(() => {});
    throw err;
  }
}

async function readJsonSafe(filePath) {
  try {
    const text = await fs.readFile(filePath, "utf8");
    return JSON.parse(text);
  } catch {
    return null;
  }
}

async function postVndbQuery(body, { timeoutMs = 20_000, retries = 3 } = {}) {
  let attempt = 0;
  while (true) {
    try {
      const response = await fetch(VNDB_API_URL, {
        method: "POST",
        headers: {
          "Content-Type": "application/json",
          Accept: "application/json",
        },
        body: JSON.stringify(body),
        signal: AbortSignal.timeout(timeoutMs),
      });

      if (response.status === 429 || response.status >= 500) {
        const retryAfterSec = Number(response.headers.get("retry-after"));
        const waitMs =
          Number.isFinite(retryAfterSec) && retryAfterSec > 0
            ? Math.min(retryAfterSec * 1000, 30_000)
            : 1000 * 2 ** attempt;
        if (attempt < retries) {
          attempt += 1;
          await sleep(waitMs);
          continue;
        }
      }

      const text = await response.text();
      if (!response.ok) {
        throw new Error(`VNDB HTTP ${response.status}: ${text.slice(0, 240)}`);
      }
      const parsed = JSON.parse(text);
      return Array.isArray(parsed?.results) ? parsed.results : [];
    } catch (err) {
      if (attempt >= retries) {
        const causeMsg = err?.cause?.message ? ` (${err.cause.message})` : "";
        throw new Error(`${err.message}${causeMsg}`);
      }
      attempt += 1;
      await sleep(800 * 2 ** attempt);
    }
  }
}

function getCachePaths(workDir = DEFAULT_WORK_DIR) {
  const resolved = path.resolve(workDir);
  return {
    prefetchFile: path.join(resolved, "vndb_prefetch.json"),
    cacheDir: path.join(resolved, "vndb_cache"),
  };
}

function makeCacheKeyPath(cacheDir, prefix, rawKey) {
  const digest = crypto
    .createHash("sha1")
    .update(`${prefix}:${rawKey}`)
    .digest("hex");
  return path.join(cacheDir, `${prefix}_${digest}.json`);
}

export async function fetchVnByIds(
  rawIds,
  { workDir = DEFAULT_WORK_DIR, noNetwork = false, chunkSize = 45 } = {},
) {
  const normalizedIds = [
    ...new Set(
      rawIds
        .map((id) => String(id).trim().toLowerCase())
        .filter((id) => /^v\d+$/.test(id)),
    ),
  ];

  const { prefetchFile, cacheDir } = getCachePaths(workDir);
  const resultMap = new Map();

  const prefetchData = existsSync(prefetchFile)
    ? await readJsonSafe(prefetchFile)
    : null;
  if (prefetchData && typeof prefetchData === "object") {
    for (const id of normalizedIds) {
      if (id in prefetchData && prefetchData[id]) {
        resultMap.set(id, prefetchData[id]);
      }
    }
  }

  const missingIds = [];
  for (const id of normalizedIds) {
    if (resultMap.has(id)) continue;
    const singleCachePath = makeCacheKeyPath(cacheDir, "id", id);
    const cached = existsSync(singleCachePath)
      ? await readJsonSafe(singleCachePath)
      : null;
    if (cached && cached.found !== undefined) {
      if (cached.entry) {
        resultMap.set(id, cached.entry);
      }
    } else {
      missingIds.push(id);
    }
  }

  if (noNetwork || missingIds.length === 0) {
    return resultMap;
  }

  for (let i = 0; i < missingIds.length; i += chunkSize) {
    const slice = missingIds.slice(i, i + chunkSize);
    const filters =
      slice.length === 1
        ? ["id", "=", slice[0]]
        : ["or", ...slice.map((id) => ["id", "=", id])];

    const results = await postVndbQuery({
      filters,
      fields: VNDB_FIELDS,
      results: slice.length,
    });

    const returnedSet = new Set();
    for (const rawVn of results) {
      const summary = summarizeVnEntry(rawVn);
      const key = summary.id.toLowerCase();
      returnedSet.add(key);
      resultMap.set(key, summary);
      await writeJsonAtomically(makeCacheKeyPath(cacheDir, "id", key), {
        found: true,
        entry: summary,
      });
    }

    for (const requestedId of slice) {
      if (!returnedSet.has(requestedId)) {
        await writeJsonAtomically(
          makeCacheKeyPath(cacheDir, "id", requestedId),
          { found: false, entry: null },
        );
      }
    }

    if (i + chunkSize < missingIds.length) {
      await sleep(300);
    }
  }

  return resultMap;
}

export async function searchVnByKeyword(
  keyword,
  { workDir = DEFAULT_WORK_DIR, noNetwork = false, maxResults = 6 } = {},
) {
  const trimmed = String(keyword ?? "").trim();
  if (!trimmed) {
    return [];
  }

  const { cacheDir } = getCachePaths(workDir);
  const cachePath = makeCacheKeyPath(
    cacheDir,
    "search",
    trimmed.toLowerCase(),
  );
  const cached = existsSync(cachePath) ? await readJsonSafe(cachePath) : null;
  if (cached && Array.isArray(cached.results)) {
    return cached.results;
  }

  if (noNetwork) {
    return [];
  }

  const rawResults = await postVndbQuery({
    filters: ["search", "=", trimmed],
    fields: VNDB_FIELDS,
    results: maxResults,
  });

  const summaries = rawResults.map(summarizeVnEntry);
  await writeJsonAtomically(cachePath, {
    query: trimmed,
    results: summaries,
  });
  return summaries;
}

export async function savePrefetchDictionary(
  entriesByIdMap,
  workDir = DEFAULT_WORK_DIR,
) {
  const { prefetchFile } = getCachePaths(workDir);
  const existing =
    (existsSync(prefetchFile) ? await readJsonSafe(prefetchFile) : null) ?? {};
  const merged = { ...existing };
  for (const [id, summary] of entriesByIdMap.entries()) {
    merged[id] = summary;
  }
  await writeJsonAtomically(prefetchFile, merged);
  return prefetchFile;
}

function printHelp() {
  process.stdout.write(`用法:
  node scripts/vndb-lookup.mjs [--id v29445,v48532] [--search "关键词"] [选项]

选项:
  --id <ids>          按 VNDB ID 查询，支持逗号分隔或重复传入
  --search <query>    按标题关键词模糊检索（可重复传入，单次最多建议 5 个）
  --work-dir <dir>    工作缓存目录（默认: ${DEFAULT_WORK_DIR}）
  --no-network        仅读取本地缓存，不发起网络请求
  -h, --help          显示帮助
`);
}

async function main() {
  const { values } = parseArgs({
    args: process.argv.slice(2),
    options: {
      id: { type: "string", multiple: true },
      search: { type: "string", multiple: true },
      "work-dir": { type: "string" },
      "no-network": { type: "boolean", default: false },
      help: { type: "boolean", short: "h", default: false },
    },
    strict: true,
  });

  if (values.help) {
    printHelp();
    return;
  }

  const workDir = values["work-dir"] ?? DEFAULT_WORK_DIR;
  const noNetwork = Boolean(values["no-network"]);

  const ids = (values.id ?? [])
    .flatMap((part) => part.split(","))
    .map((s) => s.trim())
    .filter(Boolean);
  const searches = (values.search ?? []).map((s) => s.trim()).filter(Boolean);

  if (ids.length === 0 && searches.length === 0) {
    printHelp();
    process.exitCode = 1;
    return;
  }

  const output = {};

  if (ids.length > 0) {
    const byId = await fetchVnByIds(ids, { workDir, noNetwork });
    output.by_id = Object.fromEntries(
      ids.map((id) => {
        const key = id.toLowerCase();
        return [key, byId.get(key) ?? null];
      }),
    );
  }

  if (searches.length > 0) {
    output.by_search = {};
    for (let i = 0; i < searches.length; i += 1) {
      const q = searches[i];
      output.by_search[q] = await searchVnByKeyword(q, { workDir, noNetwork });
      if (i + 1 < searches.length && !noNetwork) {
        await sleep(250);
      }
    }
  }

  process.stdout.write(`${JSON.stringify(output, null, 2)}\n`);
}

function isExecutedDirectly() {
  if (!process.argv[1]) return false;
  try {
    return (
      realpathSync(fileURLToPath(import.meta.url)) ===
      realpathSync(process.argv[1])
    );
  } catch {
    return fileURLToPath(import.meta.url) === path.resolve(process.argv[1]);
  }
}

if (isExecutedDirectly()) {
  main().catch((err) => {
    process.stderr.write(`VNDB 查询失败: ${err.message}\n`);
    process.exitCode = 1;
  });
}
