#!/usr/bin/env node

/**
 * 分片输出强校验门禁脚本。
 *
 * 每个并行识别 Worker 在调用 worker_done 前必须通过此脚本校验：
 * 1. 输出 JSONL 格式合法且与输入分片的 unit_id 一一对应（无漏行、无重行、无未知 ID）。
 * 2. 所有枚举字段、数组/字符串/布尔类型合法。
 * 3. 输入已包含的 filename_vndb_id 原样保留不丢失。
 * 4. 有效资源标题已剥离常见压缩扩展名、(files) 与 [v数字] 尾巴。
 */

import { existsSync, realpathSync } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

export const NAMING_RULE_IDS = Object.freeze([
  "R1_DATE_BRAND_STD",
  "R2_PREFIX_TAG_DATE_BRAND",
  "R3_DATE_BRAND_DUAL_TITLE",
  "R4_BRAND_NO_DATE",
  "R5_DIR_CONTEXT_SUBFILE",
  "R6_PLAIN_TITLE_ONLY",
  "R7_COLLECTION_PACK",
  "R8_ANOMALY",
]);

export const TITLE_SOURCES = Object.freeze(["name", "dir", "both", "none"]);

export const RESOURCE_ROLES = Object.freeze([
  "main",
  "patch",
  "dlc",
  "ost",
  "artbook_extra",
  "save",
  "collection",
  "missing_notice",
  "doc",
  "ignore",
]);

export const LOCALIZATION_TYPES = Object.freeze([
  "official_zh",
  "fan_zh",
  "ai_or_mtl",
  "raw",
  "multi",
  "unknown",
  "none",
]);

export const PLATFORM_SOURCES = Object.freeze([
  "steam",
  "dl",
  "dvd_bd",
  "pc",
  "emulator",
  "unknown",
  "none",
]);

export const PACK_FORMATS = Object.freeze([
  "files",
  "archive",
  "notice_or_doc",
  "unknown",
]);

export const VNDB_ID_SOURCES = Object.freeze([
  "filename",
  "api_matched",
  "nodata_marked",
  "none",
]);

export const VNDB_CHECK_STATUSES = Object.freeze([
  "verified_match",
  "conflict",
  "not_checked",
  "no_match",
]);

export const CONFIDENCE_LEVELS = Object.freeze(["high", "medium", "low"]);

const NAMING_SET = new Set(NAMING_RULE_IDS);
const TITLE_SRC_SET = new Set(TITLE_SOURCES);
const ROLE_SET = new Set(RESOURCE_ROLES);
const LOC_TYPE_SET = new Set(LOCALIZATION_TYPES);
const PLATFORM_SET = new Set(PLATFORM_SOURCES);
const PACK_FMT_SET = new Set(PACK_FORMATS);
const VNDB_SRC_SET = new Set(VNDB_ID_SOURCES);
const VNDB_CHK_SET = new Set(VNDB_CHECK_STATUSES);
const CONF_SET = new Set(CONFIDENCE_LEVELS);

const NON_IGNORED_ROLES = new Set([
  "main",
  "patch",
  "dlc",
  "ost",
  "artbook_extra",
  "save",
  "collection",
]);

function isNullableString(v) {
  return v === null || typeof v === "string";
}

function isStringArray(v) {
  return Array.isArray(v) && v.every((item) => typeof item === "string");
}

export function normalizeShardId(rawShard) {
  const cleaned = String(rawShard).trim().replace(/^shard_/, "");
  if (/^\d+$/.test(cleaned)) {
    return cleaned.padStart(2, "0");
  }
  throw new Error(`无效的分片编号: ${rawShard}`);
}

export function validateSingleOutputRecord(rec, inputUnit, lineNo) {
  const errors = [];
  const ctx = `第 ${lineNo} 行 (unit_id=${rec?.unit_id ?? "unknown"})`;

  if (!NAMING_SET.has(rec.naming_rule_id)) {
    errors.push(`${ctx}: naming_rule_id 非法 (${rec.naming_rule_id})`);
  }
  if (!TITLE_SRC_SET.has(rec.title_source)) {
    errors.push(`${ctx}: title_source 非法 (${rec.title_source})`);
  }
  if (!ROLE_SET.has(rec.resource_role)) {
    errors.push(`${ctx}: resource_role 非法 (${rec.resource_role})`);
  }
  if (!LOC_TYPE_SET.has(rec.localization_type)) {
    errors.push(`${ctx}: localization_type 非法 (${rec.localization_type})`);
  }
  if (!PLATFORM_SET.has(rec.platform_or_source)) {
    errors.push(`${ctx}: platform_or_source 非法 (${rec.platform_or_source})`);
  }
  if (!PACK_FMT_SET.has(rec.pack_format)) {
    errors.push(`${ctx}: pack_format 非法 (${rec.pack_format})`);
  }
  if (!VNDB_SRC_SET.has(rec.vndb_id_source)) {
    errors.push(`${ctx}: vndb_id_source 非法 (${rec.vndb_id_source})`);
  }
  if (!VNDB_CHK_SET.has(rec.vndb_check_status)) {
    errors.push(`${ctx}: vndb_check_status 非法 (${rec.vndb_check_status})`);
  }
  if (!CONF_SET.has(rec.confidence)) {
    errors.push(`${ctx}: confidence 非法 (${rec.confidence})`);
  }

  for (const field of [
    "title_primary",
    "title_ja",
    "title_zh",
    "title_en",
    "brand_raw",
    "release_date_raw",
    "release_date",
    "game_version",
    "filename_vndb_id",
    "vndb_id",
    "vndb_official_title",
    "review_reason",
  ]) {
    if (!isNullableString(rec[field])) {
      errors.push(`${ctx}: ${field} 必须是字符串或 null`);
    }
  }

  for (const arrField of [
    "alt_titles",
    "included_titles",
    "languages",
    "localization_groups",
    "edition_tags",
    "censorship_tags",
  ]) {
    if (!isStringArray(rec[arrField])) {
      errors.push(`${ctx}: ${arrField} 必须是字符串数组`);
    }
  }

  if (typeof rec.is_collection !== "boolean") {
    errors.push(`${ctx}: is_collection 必须是布尔值`);
  }
  if (typeof rec.needs_review !== "boolean") {
    errors.push(`${ctx}: needs_review 必须是布尔值`);
  }
  if (rec.needs_review === true && (!rec.review_reason || !rec.review_reason.trim())) {
    errors.push(`${ctx}: needs_review=true 时必须填写非空 review_reason`);
  }

  if (NON_IGNORED_ROLES.has(rec.resource_role)) {
    if (!rec.title_primary || !rec.title_primary.trim()) {
      errors.push(`${ctx}: resource_role=${rec.resource_role} 时 title_primary 不能为空`);
    } else {
      if (/\.(?:rar|7z|zip|txt|md)$/i.test(rec.title_primary.trim())) {
        errors.push(`${ctx}: title_primary 未剥离文件扩展名 (${rec.title_primary})`);
      }
      if (/\(files\)|\[v\d+\]/i.test(rec.title_primary)) {
        errors.push(`${ctx}: title_primary 仍残留 (files) 或 [v数字] 标记 (${rec.title_primary})`);
      }
    }
  }

  const expectedFnVndb = inputUnit?.hints?.filename_vndb_id ?? null;
  if (rec.filename_vndb_id !== expectedFnVndb) {
    errors.push(
      `${ctx}: filename_vndb_id (${rec.filename_vndb_id}) 必须与输入文件名自带值 (${expectedFnVndb}) 完全一致`,
    );
  }

  if (rec.vndb_id !== null && !/^v\d+$/.test(rec.vndb_id)) {
    errors.push(`${ctx}: vndb_id 格式非法 (${rec.vndb_id})，应为 v+数字 或 null`);
  }

  if (
    expectedFnVndb !== null &&
    rec.vndb_check_status !== "conflict" &&
    rec.vndb_id === null
  ) {
    errors.push(
      `${ctx}: 输入已含 filename_vndb_id=${expectedFnVndb} 且非 conflict 时，vndb_id 不可为 null`,
    );
  }

  if (
    rec.release_date !== null &&
    !/^\d{4}-\d{2}(?:-\d{2})?$/.test(rec.release_date)
  ) {
    errors.push(
      `${ctx}: release_date 格式非法 (${rec.release_date})，仅允许 YYYY-MM-DD、YYYY-MM 或 null`,
    );
  }

  return errors;
}

export async function validateShardFiles(
  rawShardId,
  workDir = "data/openlist_work",
) {
  const shardId = normalizeShardId(rawShardId);
  const resolvedWorkDir = path.resolve(workDir);
  const inputPath = path.join(
    resolvedWorkDir,
    "shards",
    `shard_${shardId}.input.jsonl`,
  );
  const outputPath = path.join(
    resolvedWorkDir,
    "outputs",
    `shard_${shardId}.output.jsonl`,
  );
  const stampPath = path.join(
    resolvedWorkDir,
    "outputs",
    `shard_${shardId}.validated.json`,
  );

  if (!existsSync(inputPath)) {
    throw new Error(`找不到输入分片文件: ${inputPath}`);
  }
  if (!existsSync(outputPath)) {
    throw new Error(`找不到输出分片文件: ${outputPath}`);
  }

  const inputLines = (await fs.readFile(inputPath, "utf8"))
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);
  const inputMap = new Map();
  for (const line of inputLines) {
    const unit = JSON.parse(line);
    inputMap.set(unit.unit_id, unit);
  }

  const outputRawLines = (await fs.readFile(outputPath, "utf8"))
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean);

  const errors = [];
  const seenIds = new Set();
  const parsedRecords = [];

  for (let i = 0; i < outputRawLines.length; i += 1) {
    const lineNo = i + 1;
    let rec;
    try {
      rec = JSON.parse(outputRawLines[i]);
    } catch (err) {
      errors.push(`第 ${lineNo} 行 JSON 解析失败: ${err.message}`);
      continue;
    }

    if (!rec || typeof rec !== "object" || typeof rec.unit_id !== "string") {
      errors.push(`第 ${lineNo} 行缺少字符串类型的 unit_id`);
      continue;
    }

    if (seenIds.has(rec.unit_id)) {
      errors.push(`第 ${lineNo} 行出现重复的 unit_id: ${rec.unit_id}`);
      continue;
    }
    seenIds.add(rec.unit_id);

    const inputUnit = inputMap.get(rec.unit_id);
    if (!inputUnit) {
      errors.push(`第 ${lineNo} 行包含不属于本分片的 unit_id: ${rec.unit_id}`);
      continue;
    }

    const fieldErrors = validateSingleOutputRecord(rec, inputUnit, lineNo);
    errors.push(...fieldErrors);
    parsedRecords.push(rec);
  }

  const missingIds = [];
  for (const expectedId of inputMap.keys()) {
    if (!seenIds.has(expectedId)) {
      missingIds.push(expectedId);
    }
  }
  if (missingIds.length > 0) {
    errors.push(
      `缺失 ${missingIds.length} 条输入 unit_id: ${missingIds.slice(0, 20).join(", ")}${missingIds.length > 20 ? " ..." : ""}`,
    );
  }

  if (errors.length > 0) {
    await fs.unlink(stampPath).catch(() => {});
    return {
      ok: false,
      shardId,
      expectedCount: inputMap.size,
      actualCount: outputRawLines.length,
      errors,
    };
  }

  const ruleCounts = {};
  let needsReviewCount = 0;
  let vndbIdCount = 0;
  for (const r of parsedRecords) {
    ruleCounts[r.naming_rule_id] = (ruleCounts[r.naming_rule_id] ?? 0) + 1;
    if (r.needs_review) needsReviewCount += 1;
    if (r.vndb_id) vndbIdCount += 1;
  }

  const summary = {
    ok: true,
    shardId,
    validatedAt: new Date().toISOString(),
    unitCount: parsedRecords.length,
    vndbIdCount,
    needsReviewCount,
    ruleCounts,
  };
  await fs.writeFile(stampPath, `${JSON.stringify(summary, null, 2)}\n`, "utf8");

  return { ok: true, ...summary, errors: [] };
}

async function main() {
  const { values } = parseArgs({
    args: process.argv.slice(2),
    options: {
      shard: { type: "string", short: "s" },
      "work-dir": { type: "string" },
      help: { type: "boolean", short: "h", default: false },
    },
    strict: true,
  });

  if (values.help || !values.shard) {
    process.stdout.write(
      `用法: node scripts/validate-shard.mjs --shard <01> [--work-dir data/openlist_work]\n`,
    );
    process.exitCode = values.help ? 0 : 1;
    return;
  }

  const res = await validateShardFiles(
    values.shard,
    values["work-dir"] ?? "data/openlist_work",
  );
  if (!res.ok) {
    process.stderr.write(
      `VALIDATION FAILED: shard_${res.shardId} (期望 ${res.expectedCount} 条，实际读取 ${res.actualCount} 行，共 ${res.errors.length} 处错误)\n`,
    );
    for (const err of res.errors.slice(0, 40)) {
      process.stderr.write(`  - ${err}\n`);
    }
    if (res.errors.length > 40) {
      process.stderr.write(`  ... 其余 ${res.errors.length - 40} 处错误已省略\n`);
    }
    process.exitCode = 1;
    return;
  }

  process.stdout.write(
    `VALIDATED OK: shard_${res.shardId} (共 ${res.unitCount} 条，含 vndb_id ${res.vndbIdCount} 条，待人工复核 ${res.needsReviewCount} 条)\n`,
  );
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
    process.stderr.write(`分片校验异常: ${err.message}\n`);
    process.exitCode = 1;
  });
}
