#!/usr/bin/env node

/**
 * 递归抓取 OpenList 指定目录下的文件清单并导出 UTF-8 CSV。
 *
 * 默认抓取范围：
 *   - /Galgame汉化合集-反代
 *   - /Cloudflare/2026
 * 遍历时自动跳过名称包含 krkr（不区分大小写）的目录和文件。
 *
 * 可选凭据仅通过环境变量读取，避免暴露在命令行参数与终端历史中：
 *   - OPENLIST_TOKEN     访问令牌（写入请求头 Authorization）
 *   - OPENLIST_PASSWORD  目录访问密码（写入 /api/fs/list 请求体 password）
 */

import { realpathSync } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { parseArgs } from "node:util";
import { fileURLToPath } from "node:url";

export const DEFAULT_ROOTS = Object.freeze([
  "/Galgame汉化合集-反代",
  "/Cloudflare/2026",
]);

export const DEFAULT_OUTPUT = "data/openlist_files.csv";
const DEFAULT_PER_PAGE = 100;
const DEFAULT_CONCURRENCY = 3;
const DEFAULT_DELAY_MS = 0;
const DEFAULT_TIMEOUT_MS = 30_000;
const DEFAULT_RETRIES = 3;

const KRKR_PATTERN = /krkr/i;

function printHelp() {
  const helpText = `用法:
  node scripts/openlist-ls.mjs --base-url <url> [选项]

必填参数（或对应环境变量）:
  --base-url <url>        OpenList 站点地址，例如 https://pan.example.com
                          （环境变量: OPENLIST_BASE_URL）

可选参数:
  --sub-path <path>       部署子路径，例如 /openlist（默认为空）
                          （环境变量: OPENLIST_SUB_PATH）
  -r, --root <path>       要递归抓取的目录路径，可多次传入；
                          不传时默认抓取:
                            /Galgame汉化合集-反代
                            /Cloudflare/2026
  -o, --output <file>     输出 CSV 路径（默认: ${DEFAULT_OUTPUT}）
                          （环境变量: OPENLIST_OUTPUT）
  --per-page <n>          /api/fs/list 单页请求数量（默认: ${DEFAULT_PER_PAGE}）
                          （环境变量: OPENLIST_PER_PAGE）
  --concurrency <n>       并发遍历目录数（默认: ${DEFAULT_CONCURRENCY}）
                          （环境变量: OPENLIST_CONCURRENCY）
  --delay-ms <n>          单次接口请求前等待毫秒数（默认: ${DEFAULT_DELAY_MS}）
                          （环境变量: OPENLIST_DELAY_MS）
  --timeout-ms <n>        单次 HTTP 请求超时毫秒数（默认: ${DEFAULT_TIMEOUT_MS}）
                          （环境变量: OPENLIST_TIMEOUT_MS）
  --retries <n>           网络异常、429 或 5xx 最大重试次数（默认: ${DEFAULT_RETRIES}）
                          （环境变量: OPENLIST_RETRIES）
  --refresh               请求 OpenList 强制刷新源存储缓存（默认关闭）
  -h, --help              显示帮助信息

可选鉴权环境变量（仅从环境变量读取，不接受命令行传参）:
  OPENLIST_TOKEN          OpenList 访问令牌（Authorization 请求头）
  OPENLIST_PASSWORD       OpenList 目录密码（/api/fs/list password 字段）

示例:
  node scripts/openlist-ls.mjs --base-url https://pan.example.com
  node scripts/openlist-ls.mjs --base-url https://example.com --sub-path /openlist -o data/openlist_files.csv
`;
  process.stdout.write(helpText);
}

function parsePositiveInt(rawValue, flagName, { allowZero = false } = {}) {
  const num = Number(rawValue);
  const min = allowZero ? 0 : 1;
  if (!Number.isInteger(num) || num < min) {
    throw new Error(
      `参数 ${flagName} 必须是${allowZero ? "大于等于 0" : "大于等于 1"}的整数，收到: ${rawValue}`,
    );
  }
  return num;
}

export function normalizeSubPath(rawSubPath = "") {
  const trimmed = rawSubPath.trim();
  if (!trimmed || trimmed === "/") {
    return "";
  }
  const withLeadingSlash = trimmed.startsWith("/") ? trimmed : `/${trimmed}`;
  return withLeadingSlash.replace(/\/+$/, "");
}

export function normalizeRootPath(rawRoot) {
  if (typeof rawRoot !== "string" || rawRoot.trim() === "") {
    throw new Error("抓取根目录路径不能为空");
  }
  const withLeadingSlash = rawRoot.startsWith("/") ? rawRoot : `/${rawRoot}`;
  if (withLeadingSlash === "/") {
    return "/";
  }
  return withLeadingSlash.replace(/\/+$/, "");
}

export function resolveSiteEndpoint(rawBaseUrl, rawSubPath = "") {
  if (!rawBaseUrl || !rawBaseUrl.trim()) {
    throw new Error(
      "缺少 OpenList 站点地址，请通过 --base-url 或环境变量 OPENLIST_BASE_URL 指定（使用 --help 查看说明）",
    );
  }

  let parsed;
  try {
    parsed = new URL(rawBaseUrl.trim());
  } catch {
    throw new Error(`无效的站点 URL: ${rawBaseUrl}`);
  }

  if (parsed.protocol !== "http:" && parsed.protocol !== "https:") {
    throw new Error(`站点 URL 仅支持 http 或 https 协议: ${rawBaseUrl}`);
  }

  if (parsed.username || parsed.password) {
    throw new Error(
      "禁止在站点 URL 中内嵌账号密码，请改用环境变量 OPENLIST_TOKEN 或 OPENLIST_PASSWORD",
    );
  }

  if (parsed.search || parsed.hash) {
    throw new Error("站点 URL 不应包含查询参数或锚点片段");
  }

  const urlSubPath = normalizeSubPath(parsed.pathname);
  const argSubPath = normalizeSubPath(rawSubPath);

  let effectiveSubPath = urlSubPath;
  if (argSubPath) {
    if (!urlSubPath || urlSubPath === argSubPath) {
      effectiveSubPath = argSubPath;
    } else {
      effectiveSubPath = `${urlSubPath}${argSubPath}`;
    }
  }

  const sitePrefix = `${parsed.origin}${effectiveSubPath}`;
  return {
    sitePrefix,
    listApiUrl: `${sitePrefix}/api/fs/list`,
  };
}

/**
 * 拼接 OpenList 路径，严格保留接口返回的原始文件名字符（不做 trim 或 Unicode 归一化）。
 */
export function joinOpenListPath(parentDir, rawEntryName) {
  return parentDir === "/"
    ? `/${rawEntryName}`
    : `${parentDir}/${rawEntryName}`;
}

/**
 * 对 OpenList 路径按段做 URL 编码，保留斜杠层级结构，生成可直接打开详情页的 URL。
 */
export function buildPageUrl(sitePrefix, fullOpenListPath) {
  const encodedPath = fullOpenListPath
    .split("/")
    .map((segment) => encodeURIComponent(segment))
    .join("/");
  return `${sitePrefix}${encodedPath}`;
}

export function isKrkrName(name) {
  return KRKR_PATTERN.test(name);
}

export function hasKrkrPathSegment(openListPath) {
  return openListPath.split("/").some((segment) => isKrkrName(segment));
}

export function escapeCsvField(value) {
  const text = String(value);
  if (/[",\r\n]|^\s|\s$/.test(text)) {
    return `"${text.replace(/"/g, '""')}"`;
  }
  return text;
}

export function formatCsvContent(rows) {
  const lines = ["path,name,page_url"];
  for (const row of rows) {
    lines.push(
      `${escapeCsvField(row.path)},${escapeCsvField(row.name)},${escapeCsvField(row.pageUrl)}`,
    );
  }
  return `${lines.join("\n")}\n`;
}

function sleep(ms, abortSignal) {
  if (ms <= 0) {
    return Promise.resolve();
  }
  return new Promise((resolve, reject) => {
    if (abortSignal?.aborted) {
      reject(abortSignal.reason ?? new Error("Aborted"));
      return;
    }
    const timer = setTimeout(() => {
      abortSignal?.removeEventListener("abort", onAbort);
      resolve();
    }, ms);
    function onAbort() {
      clearTimeout(timer);
      reject(abortSignal.reason ?? new Error("Aborted"));
    }
    abortSignal?.addEventListener("abort", onAbort, { once: true });
  });
}

function parseRetryAfterMs(headerValue) {
  if (!headerValue) {
    return null;
  }
  const seconds = Number(headerValue);
  if (Number.isFinite(seconds) && seconds >= 0) {
    return Math.min(Math.ceil(seconds * 1000), 60_000);
  }
  const retryDate = Date.parse(headerValue);
  if (!Number.isNaN(retryDate)) {
    const delta = retryDate - Date.now();
    return delta > 0 ? Math.min(delta, 60_000) : 0;
  }
  return null;
}

class OpenListError extends Error {
  constructor(message, { retryable = false } = {}) {
    super(message);
    this.name = "OpenListError";
    this.retryable = retryable;
  }
}

function isRetryableStatus(statusCode) {
  return statusCode === 408 || statusCode === 429 || statusCode >= 500;
}

function formatErrorMessage(err) {
  if (!(err instanceof Error)) {
    return String(err);
  }
  const cause = err.cause;
  if (cause instanceof Error && cause.message) {
    const codePrefix = cause.code ? `${cause.code}: ` : "";
    return `${err.message} (${codePrefix}${cause.message})`;
  }
  return err.message;
}

export async function fetchListPage({
  listApiUrl,
  dirPath,
  page,
  perPage,
  refresh,
  token,
  password,
  timeoutMs,
  retries,
  delayMs,
  abortSignal,
  fetchImpl = globalThis.fetch,
}) {
  const headers = {
    "Content-Type": "application/json",
    Accept: "application/json",
  };
  if (token) {
    headers.Authorization = token;
  }

  const requestBody = JSON.stringify({
    path: dirPath,
    password: password ?? "",
    page,
    per_page: perPage,
    refresh: Boolean(refresh),
  });

  let attempt = 0;
  while (true) {
    if (abortSignal?.aborted) {
      throw abortSignal.reason ?? new Error("请求已中止");
    }

    if (delayMs > 0) {
      await sleep(delayMs, abortSignal);
    }

    let retryWaitMs = Math.min(500 * 2 ** attempt, 8_000);

    try {
      const signals = [AbortSignal.timeout(timeoutMs)];
      if (abortSignal) {
        signals.push(abortSignal);
      }

      const response = await fetchImpl(listApiUrl, {
        method: "POST",
        headers,
        body: requestBody,
        signal: AbortSignal.any(signals),
      });

      const retryAfterMs = parseRetryAfterMs(
        response.headers.get("retry-after"),
      );
      if (retryAfterMs !== null) {
        retryWaitMs = Math.max(retryWaitMs, retryAfterMs);
      }

      const rawText = await response.text();
      let payload;
      try {
        payload = JSON.parse(rawText);
      } catch {
        const retryable = isRetryableStatus(response.status);
        throw new OpenListError(
          `接口未返回有效 JSON（HTTP ${response.status}, path=${dirPath}, page=${page}），请检查 --base-url 与 --sub-path 是否正确`,
          { retryable },
        );
      }

      // OpenList 常在 HTTP 200 响应体中通过 code 字段标识业务错误
      const apiCode =
        typeof payload?.code === "number" ? payload.code : response.status;

      if (!response.ok || apiCode !== 200) {
        const retryable =
          isRetryableStatus(response.status) || isRetryableStatus(apiCode);
        const apiMessage = payload?.message || response.statusText || "未知错误";
        throw new OpenListError(
          `OpenList /api/fs/list 请求失败（code=${apiCode}, HTTP=${response.status}, path=${dirPath}, page=${page}）: ${apiMessage}`,
          { retryable },
        );
      }

      return payload.data ?? { content: [], total: 0 };
    } catch (err) {
      if (abortSignal?.aborted) {
        throw err;
      }

      const isRetryable =
        err instanceof OpenListError
          ? err.retryable
          : err?.name === "TimeoutError" || err instanceof TypeError;

      if (!isRetryable || attempt >= retries) {
        throw err;
      }

      attempt += 1;
      process.stderr.write(
        `[重试 ${attempt}/${retries}] path=${dirPath} page=${page}: ${formatErrorMessage(err)}\n`,
      );
      await sleep(retryWaitMs, abortSignal);
    }
  }
}

export async function crawlOpenList({
  baseUrl,
  subPath = "",
  roots = DEFAULT_ROOTS,
  perPage = DEFAULT_PER_PAGE,
  concurrency = DEFAULT_CONCURRENCY,
  delayMs = DEFAULT_DELAY_MS,
  timeoutMs = DEFAULT_TIMEOUT_MS,
  retries = DEFAULT_RETRIES,
  refresh = false,
  token = "",
  password = "",
  fetchImpl = globalThis.fetch,
  onProgress = null,
}) {
  const { sitePrefix, listApiUrl } = resolveSiteEndpoint(baseUrl, subPath);

  const normalizedRoots = [];
  const rootIndexByPath = new Map();
  for (const rawRoot of roots) {
    const normalized = normalizeRootPath(rawRoot);
    if (!rootIndexByPath.has(normalized)) {
      rootIndexByPath.set(normalized, normalizedRoots.length);
      normalizedRoots.push(normalized);
    }
  }

  const stats = {
    scannedDirs: 0,
    skippedDirs: 0,
    skippedFiles: 0,
    collectedFiles: 0,
  };

  const queue = [];
  const visitedDirs = new Set();

  for (const rootDir of normalizedRoots) {
    if (hasKrkrPathSegment(rootDir)) {
      stats.skippedDirs += 1;
      continue;
    }
    visitedDirs.add(rootDir);
    queue.push({ dirPath: rootDir, rootIndex: rootIndexByPath.get(rootDir) });
  }

  const rawRecords = [];
  const abortController = new AbortController();
  let inFlight = 0;
  let fatalError = null;
  const waiters = [];

  const notifyWaiters = () => {
    while (waiters.length > 0) {
      waiters.shift()();
    }
  };

  async function scanSingleDirectory(dirPath, rootIndex) {
    const discoveredSubDirs = [];
    const seenEntriesInDir = new Set();
    let page = 1;
    let fetchedCount = 0;

    while (true) {
      const data = await fetchListPage({
        listApiUrl,
        dirPath,
        page,
        perPage,
        refresh,
        token,
        password,
        timeoutMs,
        retries,
        delayMs,
        abortSignal: abortController.signal,
        fetchImpl,
      });

      const content = Array.isArray(data?.content) ? data.content : [];
      if (content.length === 0) {
        break;
      }

      let newItemCount = 0;
      for (const item of content) {
        if (!item || typeof item.name !== "string" || item.name.length === 0) {
          continue;
        }

        const entryKey = `${item.is_dir ? "d" : "f"}:${item.name}`;
        if (seenEntriesInDir.has(entryKey)) {
          continue;
        }
        seenEntriesInDir.add(entryKey);
        newItemCount += 1;

        if (isKrkrName(item.name)) {
          if (item.is_dir) {
            stats.skippedDirs += 1;
          } else {
            stats.skippedFiles += 1;
          }
          continue;
        }

        const childPath = joinOpenListPath(dirPath, item.name);
        if (item.is_dir) {
          discoveredSubDirs.push({ dirPath: childPath, rootIndex });
        } else {
          rawRecords.push({
            rootIndex,
            path: childPath,
            name: item.name,
            pageUrl: buildPageUrl(sitePrefix, childPath),
          });
          stats.collectedFiles += 1;
        }
      }

      fetchedCount += content.length;
      const total = typeof data?.total === "number" ? data.total : 0;

      // 若后端忽略分页参数重复返回第一页，newItemCount 为 0 时立即终止避免死循环
      if (page > 1 && newItemCount === 0) {
        break;
      }
      if (total > 0 && fetchedCount >= total) {
        break;
      }
      if (content.length < perPage) {
        break;
      }
      page += 1;
    }

    stats.scannedDirs += 1;
    onProgress?.({ ...stats, lastDir: dirPath, pendingDirs: queue.length });
    return discoveredSubDirs;
  }

  async function worker() {
    while (!fatalError) {
      const task = queue.shift();
      if (!task) {
        if (inFlight === 0) {
          notifyWaiters();
          return;
        }
        await new Promise((resolve) => waiters.push(resolve));
        continue;
      }

      inFlight += 1;
      try {
        const subDirs = await scanSingleDirectory(task.dirPath, task.rootIndex);
        for (const sub of subDirs) {
          if (!visitedDirs.has(sub.dirPath)) {
            visitedDirs.add(sub.dirPath);
            queue.push(sub);
          }
        }
      } catch (err) {
        if (!fatalError) {
          fatalError = err;
          abortController.abort(err);
        }
      } finally {
        inFlight -= 1;
        notifyWaiters();
      }
    }
  }

  const workerCount = Math.max(1, Math.min(concurrency, 32));
  await Promise.all(Array.from({ length: workerCount }, () => worker()));

  if (fatalError) {
    throw fatalError;
  }

  // 按根目录顺序与完整路径确定性排序，并在根目录重叠时按 path 去重
  rawRecords.sort((a, b) => {
    if (a.rootIndex !== b.rootIndex) {
      return a.rootIndex - b.rootIndex;
    }
    if (a.path < b.path) return -1;
    if (a.path > b.path) return 1;
    return 0;
  });

  const rows = [];
  const seenFilePaths = new Set();
  for (const record of rawRecords) {
    if (seenFilePaths.has(record.path)) {
      continue;
    }
    seenFilePaths.add(record.path);
    rows.push({
      path: record.path,
      name: record.name,
      pageUrl: record.pageUrl,
    });
  }
  stats.collectedFiles = rows.length;

  return { rows, stats, sitePrefix, listApiUrl };
}

export async function writeCsvAtomically(outputPath, rows) {
  const resolvedPath = path.resolve(outputPath);
  const dir = path.dirname(resolvedPath);
  await fs.mkdir(dir, { recursive: true });

  const tempPath = `${resolvedPath}.${process.pid}.tmp`;
  try {
    const csvContent = formatCsvContent(rows);
    await fs.writeFile(tempPath, csvContent, "utf8");
    await fs.rename(tempPath, resolvedPath);
  } catch (err) {
    await fs.unlink(tempPath).catch(() => {});
    throw err;
  }
  return resolvedPath;
}

function parseCliOptions(argv) {
  const { values } = parseArgs({
    args: argv,
    options: {
      "base-url": { type: "string" },
      "sub-path": { type: "string" },
      root: { type: "string", short: "r", multiple: true },
      output: { type: "string", short: "o" },
      "per-page": { type: "string" },
      concurrency: { type: "string" },
      "delay-ms": { type: "string" },
      "timeout-ms": { type: "string" },
      retries: { type: "string" },
      refresh: { type: "boolean", default: false },
      help: { type: "boolean", short: "h", default: false },
    },
    strict: true,
  });

  if (values.help) {
    return { help: true };
  }

  const baseUrl = values["base-url"] ?? process.env.OPENLIST_BASE_URL ?? "";
  const subPath = values["sub-path"] ?? process.env.OPENLIST_SUB_PATH ?? "";
  const roots =
    values.root && values.root.length > 0 ? values.root : [...DEFAULT_ROOTS];
  const output =
    values.output ?? process.env.OPENLIST_OUTPUT ?? DEFAULT_OUTPUT;

  const perPage = parsePositiveInt(
    values["per-page"] ?? process.env.OPENLIST_PER_PAGE ?? DEFAULT_PER_PAGE,
    "--per-page",
  );
  const concurrency = parsePositiveInt(
    values.concurrency ??
      process.env.OPENLIST_CONCURRENCY ??
      DEFAULT_CONCURRENCY,
    "--concurrency",
  );
  const delayMs = parsePositiveInt(
    values["delay-ms"] ?? process.env.OPENLIST_DELAY_MS ?? DEFAULT_DELAY_MS,
    "--delay-ms",
    { allowZero: true },
  );
  const timeoutMs = parsePositiveInt(
    values["timeout-ms"] ??
      process.env.OPENLIST_TIMEOUT_MS ??
      DEFAULT_TIMEOUT_MS,
    "--timeout-ms",
  );
  const retries = parsePositiveInt(
    values.retries ?? process.env.OPENLIST_RETRIES ?? DEFAULT_RETRIES,
    "--retries",
    { allowZero: true },
  );

  const token = (process.env.OPENLIST_TOKEN ?? "").trim();
  const password = process.env.OPENLIST_PASSWORD ?? "";

  return {
    help: false,
    baseUrl,
    subPath,
    roots,
    output,
    perPage,
    concurrency,
    delayMs,
    timeoutMs,
    retries,
    refresh: Boolean(values.refresh),
    token,
    password,
  };
}

async function main() {
  let options;
  try {
    options = parseCliOptions(process.argv.slice(2));
  } catch (err) {
    process.stderr.write(`参数错误: ${err.message}\n`);
    process.exitCode = 1;
    return;
  }

  if (options.help) {
    printHelp();
    return;
  }

  const startAt = Date.now();
  try {
    const { sitePrefix } = resolveSiteEndpoint(options.baseUrl, options.subPath);
    process.stderr.write(
      `开始抓取 OpenList: ${sitePrefix}\n目标目录: ${options.roots.join(", ")}\n`,
    );

    const { rows, stats } = await crawlOpenList({
      ...options,
      onProgress({ scannedDirs, collectedFiles, skippedDirs, skippedFiles, lastDir }) {
        if (scannedDirs % 10 === 0) {
          process.stderr.write(
            `[进度] 已扫描目录=${scannedDirs}, 已收集文件=${collectedFiles}, 跳过krkr目录=${skippedDirs}, 跳过krkr文件=${skippedFiles} (当前: ${lastDir})\n`,
          );
        }
      },
    });

    const savedPath = await writeCsvAtomically(options.output, rows);
    const elapsedSec = ((Date.now() - startAt) / 1000).toFixed(2);

    process.stderr.write(
      `抓取完成（耗时 ${elapsedSec}s）：共扫描目录 ${stats.scannedDirs} 个，导出文件 ${stats.collectedFiles} 条，跳过 krkr 目录 ${stats.skippedDirs} 个、krkr 文件 ${stats.skippedFiles} 个。\nCSV 已写入: ${savedPath}\n`,
    );
  } catch (err) {
    process.stderr.write(`抓取失败: ${formatErrorMessage(err)}\n`);
    process.exitCode = 1;
  }
}

function isExecutedDirectly() {
  if (!process.argv[1]) {
    return false;
  }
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
  await main();
}
