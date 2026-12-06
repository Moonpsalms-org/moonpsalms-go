#!/usr/bin/env node

/**
 * 合并全部分片识别结果并与原始 CSV 3,442 行做完整性对账，输出最终交付物：
 *   1. data/openlist_parsed.jsonl        按逻辑资源单元组织的结构化全量清单（含分卷 files 明细）
 *   2. data/openlist_parsed.csv          与原 CSV 全部文件行 1:1 对齐的扁平化宽表 CSV
 *   3. data/openlist_needs_review.jsonl  需人工复核或低置信度的条目清单
 *   4. data/openlist_naming_report.md    文件命名规则分类统计与特殊样本调研报告
 */

import { realpathSync } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

import { NAMING_RULE_IDS, validateShardFiles } from "./validate-shard.mjs";

const RULE_DESCRIPTIONS = Object.freeze({
  R1_DATE_BRAND_STD: "`[YYMMDD][会社] 单语标题 + 版本/汉化后缀`",
  R2_PREFIX_TAG_DATE_BRAND:
    "`(18禁ゲーム/無修正)/[Archive] + [YYMMDD][会社] 标题 + 后缀`",
  R3_DATE_BRAND_DUAL_TITLE:
    "`[YYMMDD][会社] 日文原名 + 中文译名双语连写 + 后缀（常带 [vID]）`",
  R4_BRAND_NO_DATE: "`[会社] 标题 + 后缀（无日期段）`",
  R5_DIR_CONTEXT_SUBFILE:
    "主信息在父目录，子文件为英文/罗马音包名、多语种分包或特典/CD/存档",
  R6_PLAIN_TITLE_ONLY: "无日期无会社前缀，文件名直接为游戏标题",
  R7_COLLECTION_PACK: "单压缩包内含多部作品的合集包",
  R8_ANOMALY: "括号语法残缺、缺包说明文本或其他异形命名",
  SYSTEM_BYPASS: "目录 `README.md` 或对象存储空占位文件（预处理直接分流）",
});

function escapeCsvField(value) {
  if (value === null || value === undefined) {
    return "";
  }
  const text = String(value);
  if (/[",\r\n]|^\s|\s$/.test(text)) {
    return `"${text.replace(/"/g, '""')}"`;
  }
  return text;
}

function joinArr(arr) {
  return Array.isArray(arr) && arr.length > 0 ? arr.join(" | ") : "";
}

export async function mergeAllResults({
  workDir = "data/openlist_work",
  outJsonl = "data/openlist_parsed.jsonl",
  outCsv = "data/openlist_parsed.csv",
  outReview = "data/openlist_needs_review.jsonl",
  outReport = "data/openlist_naming_report.md",
} = {}) {
  const resolvedWork = path.resolve(workDir);
  const manifest = JSON.parse(
    await fs.readFile(path.join(resolvedWork, "manifest.json"), "utf8"),
  );
  const unitsIndex = JSON.parse(
    await fs.readFile(path.join(resolvedWork, "units_index.json"), "utf8"),
  );
  const ignoredRaw = await fs.readFile(
    path.join(resolvedWork, "ignored_rows.jsonl"),
    "utf8",
  );
  const ignoredRows = ignoredRaw
    .split("\n")
    .map((l) => l.trim())
    .filter(Boolean)
    .map((l) => JSON.parse(l));

  // 先对全部分片执行强校验
  const recognizedByUnitId = new Map();
  for (const shardInfo of manifest.shards) {
    const check = await validateShardFiles(shardInfo.shard_id, resolvedWork);
    if (!check.ok) {
      throw new Error(
        `分片 shard_${shardInfo.shard_id} 未通过校验 (${check.errors[0] ?? "unknown"})`,
      );
    }
    const outPath = path.join(
      resolvedWork,
      "outputs",
      `shard_${shardInfo.shard_id}.output.jsonl`,
    );
    const lines = (await fs.readFile(outPath, "utf8"))
      .split("\n")
      .map((l) => l.trim())
      .filter(Boolean);
    for (const line of lines) {
      const obj = JSON.parse(line);
      recognizedByUnitId.set(obj.unit_id, obj);
    }
  }

  if (recognizedByUnitId.size !== unitsIndex.length) {
    throw new Error(
      `合并数量不一致: 期望 ${unitsIndex.length} 个逻辑单元，实际收集 ${recognizedByUnitId.size} 个`,
    );
  }

  const mergedUnits = [];
  const flatCsvRecordsByRowId = new Map();

  for (const indexUnit of unitsIndex) {
    const rec = recognizedByUnitId.get(indexUnit.unit_id);
    if (!rec) {
      throw new Error(`缺失逻辑单元识别结果: ${indexUnit.unit_id}`);
    }

    const fullUnit = {
      ...rec,
      dir: indexUnit.dir,
      is_multipart: indexUnit.is_multipart,
      part_count: indexUnit.part_count,
      files: indexUnit.files,
    };
    mergedUnits.push(fullUnit);

    for (const f of indexUnit.files) {
      if (flatCsvRecordsByRowId.has(f.row_id)) {
        throw new Error(`检测到重复的原始 CSV row_id: ${f.row_id}`);
      }
      flatCsvRecordsByRowId.set(f.row_id, {
        row_id: f.row_id,
        unit_id: fullUnit.unit_id,
        part_no: f.part_no,
        part_count: fullUnit.part_count,
        naming_rule_id: fullUnit.naming_rule_id,
        resource_role: fullUnit.resource_role,
        title_source: fullUnit.title_source,
        title_primary: fullUnit.title_primary,
        title_ja: fullUnit.title_ja,
        title_zh: fullUnit.title_zh,
        title_en: fullUnit.title_en,
        alt_titles: joinArr(fullUnit.alt_titles),
        is_collection: fullUnit.is_collection ? "true" : "false",
        included_titles: joinArr(fullUnit.included_titles),
        brand_raw: fullUnit.brand_raw,
        release_date_raw: fullUnit.release_date_raw,
        release_date: fullUnit.release_date,
        languages: joinArr(fullUnit.languages),
        localization_type: fullUnit.localization_type,
        localization_groups: joinArr(fullUnit.localization_groups),
        platform_or_source: fullUnit.platform_or_source,
        pack_format: fullUnit.pack_format,
        game_version: fullUnit.game_version,
        edition_tags: joinArr(fullUnit.edition_tags),
        censorship_tags: joinArr(fullUnit.censorship_tags),
        filename_vndb_id: fullUnit.filename_vndb_id,
        vndb_id: fullUnit.vndb_id,
        vndb_id_source: fullUnit.vndb_id_source,
        vndb_check_status: fullUnit.vndb_check_status,
        vndb_official_title: fullUnit.vndb_official_title,
        confidence: fullUnit.confidence,
        needs_review: fullUnit.needs_review ? "true" : "false",
        review_reason: fullUnit.review_reason,
        path: f.path,
        name: f.name,
        page_url: f.page_url,
      });
    }
  }

  for (const ig of ignoredRows) {
    if (flatCsvRecordsByRowId.has(ig.row_id)) {
      throw new Error(`旁路行出现重复的 row_id: ${ig.row_id}`);
    }
    flatCsvRecordsByRowId.set(ig.row_id, {
      row_id: ig.row_id,
      unit_id: `IGN_${String(ig.row_id).padStart(4, "0")}`,
      part_no: 1,
      part_count: 1,
      naming_rule_id: "SYSTEM_BYPASS",
      resource_role: ig.resource_role,
      title_source: "none",
      title_primary: null,
      title_ja: null,
      title_zh: null,
      title_en: null,
      alt_titles: "",
      is_collection: "false",
      included_titles: "",
      brand_raw: null,
      release_date_raw: null,
      release_date: null,
      languages: "",
      localization_type: "none",
      localization_groups: "",
      platform_or_source: "none",
      pack_format: "notice_or_doc",
      game_version: null,
      edition_tags: "",
      censorship_tags: "",
      filename_vndb_id: null,
      vndb_id: null,
      vndb_id_source: "none",
      vndb_check_status: "not_checked",
      vndb_official_title: null,
      confidence: "high",
      needs_review: "false",
      review_reason: ig.ignore_reason,
      path: ig.path,
      name: ig.name,
      page_url: ig.page_url,
    });
  }

  if (flatCsvRecordsByRowId.size !== manifest.total_csv_rows) {
    throw new Error(
      `原始 CSV 行数对账失败: 期望 ${manifest.total_csv_rows} 行，实际还原 ${flatCsvRecordsByRowId.size} 行`,
    );
  }

  // 1. 写出全量逻辑单元 JSONL
  const resolvedJsonl = path.resolve(outJsonl);
  await fs.mkdir(path.dirname(resolvedJsonl), { recursive: true });
  await fs.writeFile(
    resolvedJsonl,
    `${mergedUnits.map((u) => JSON.stringify(u)).join("\n")}\n`,
    "utf8",
  );

  // 2. 写出待复核 JSONL
  const reviewUnits = mergedUnits.filter(
    (u) =>
      u.needs_review ||
      u.confidence !== "high" ||
      u.vndb_check_status === "conflict",
  );
  const resolvedReview = path.resolve(outReview);
  await fs.writeFile(
    resolvedReview,
    reviewUnits.length > 0
      ? `${reviewUnits.map((u) => JSON.stringify(u)).join("\n")}\n`
      : "",
    "utf8",
  );

  // 3. 写出 1:1 扁平化宽表 CSV
  const csvColumns = [
    "row_id",
    "unit_id",
    "part_no",
    "part_count",
    "naming_rule_id",
    "resource_role",
    "title_source",
    "title_primary",
    "title_ja",
    "title_zh",
    "title_en",
    "alt_titles",
    "is_collection",
    "included_titles",
    "brand_raw",
    "release_date_raw",
    "release_date",
    "languages",
    "localization_type",
    "localization_groups",
    "platform_or_source",
    "pack_format",
    "game_version",
    "edition_tags",
    "censorship_tags",
    "filename_vndb_id",
    "vndb_id",
    "vndb_id_source",
    "vndb_check_status",
    "vndb_official_title",
    "confidence",
    "needs_review",
    "review_reason",
    "path",
    "name",
    "page_url",
  ];

  const csvLines = [csvColumns.join(",")];
  for (let rowId = 1; rowId <= manifest.total_csv_rows; rowId += 1) {
    const rowObj = flatCsvRecordsByRowId.get(rowId);
    if (!rowObj) {
      throw new Error(`缺失原始 CSV 第 ${rowId} 行`);
    }
    csvLines.push(csvColumns.map((col) => escapeCsvField(rowObj[col])).join(","));
  }
  const resolvedCsv = path.resolve(outCsv);
  await fs.writeFile(resolvedCsv, `${csvLines.join("\n")}\n`, "utf8");

  // 4. 生成命名规则分类与特殊样本调研报告 Markdown
  const ruleStats = new Map();
  for (const rId of [...NAMING_RULE_IDS, "SYSTEM_BYPASS"]) {
    ruleStats.set(rId, { units: 0, files: 0, samples: [] });
  }

  const roleStats = new Map();
  let vndbFromFilename = 0;
  let vndbApiMatched = 0;
  let vndbVerified = 0;
  let vndbConflict = 0;

  for (const u of mergedUnits) {
    const bucket = ruleStats.get(u.naming_rule_id);
    if (bucket) {
      bucket.units += 1;
      bucket.files += u.files.length;
      if (bucket.samples.length < 5) {
        bucket.samples.push(u);
      }
    }
    roleStats.set(u.resource_role, (roleStats.get(u.resource_role) ?? 0) + 1);
    if (u.vndb_id_source === "filename") vndbFromFilename += 1;
    if (u.vndb_id_source === "api_matched") vndbApiMatched += 1;
    if (u.vndb_check_status === "verified_match") vndbVerified += 1;
    if (u.vndb_check_status === "conflict") vndbConflict += 1;
  }

  const sysBucket = ruleStats.get("SYSTEM_BYPASS");
  sysBucket.units = ignoredRows.length;
  sysBucket.files = ignoredRows.length;
  sysBucket.samples = ignoredRows.slice(0, 3);

  const mdLines = [
    "# OpenList 文件命名规则汇总与特殊样本调研报告",
    "",
    "## 1. 全量对账概览",
    "",
    `- **原始 CSV 总文件行数**：\`${manifest.total_csv_rows}\` 行（已 100% 对账无遗漏）`,
    `- **折叠分卷后的逻辑资源单元数**：\`${mergedUnits.length}\` 条（含多分卷包 \`${manifest.multipart_units}\` 个）`,
    `- **预处理直接分流的目录说明/空占位文件**：\`${ignoredRows.length}\` 行`,
    `- **识别出 VNDB ID 总数**：\`${vndbFromFilename + vndbApiMatched}\` 条（文件名自带 \`${vndbFromFilename}\` 条，按需 API 补齐 \`${vndbApiMatched}\` 条；核对一致 \`${vndbVerified}\` 条，冲突 \`${vndbConflict}\` 条）`,
    `- **标记需人工复核 (\`needs_review\` / 非高置信度)**：\`${reviewUnits.length}\` 条（详见 \`data/openlist_needs_review.jsonl\`）`,
    "",
    "## 2. 命名规则分类统计",
    "",
    "| 规则代号 | 逻辑单元数 | 覆盖原始文件数 | 占总文件比 | 规则结构说明 |",
    "| :--- | ---: | ---: | ---: | :--- |",
  ];

  for (const [rId, st] of ruleStats.entries()) {
    const pct = ((st.files / manifest.total_csv_rows) * 100).toFixed(2);
    mdLines.push(
      `| \`${rId}\` | ${st.units} | ${st.files} | ${pct}% | ${RULE_DESCRIPTIONS[rId] ?? ""} |`,
    );
  }

  mdLines.push("", "## 3. 资源角色 (`resource_role`) 分布", "", "| 角色 | 逻辑单元数 |", "| :--- | ---: |");
  for (const [role, cnt] of [...roleStats.entries()].sort((a, b) => b[1] - a[1])) {
    mdLines.push(`| \`${role}\` | ${cnt} |`);
  }

  mdLines.push("", "## 4. 各命名规则代表样本", "");
  for (const rId of NAMING_RULE_IDS) {
    const st = ruleStats.get(rId);
    if (!st || st.samples.length === 0) continue;
    mdLines.push(`### \`${rId}\`（共 ${st.units} 个单元 / ${st.files} 个文件）`);
    mdLines.push(`- 规则说明：${RULE_DESCRIPTIONS[rId]}`);
    for (const s of st.samples) {
      const f0 = s.files[0];
      mdLines.push(
        `- \`${f0.name}\`（目录：\`${s.dir}\`） → 主标题：\`${s.title_primary ?? "-"}\` | 原名：\`${s.title_ja ?? "-"}\` | 译名：\`${s.title_zh ?? "-"}\` | 会社：\`${s.brand_raw ?? "-"}\` | VNDB：\`${s.vndb_id ?? "-"}\``,
      );
    }
    mdLines.push("");
  }

  mdLines.push("## 5. 需人工判断的特殊与异常样本摘要", "");
  if (reviewUnits.length === 0) {
    mdLines.push("无待人工复核样本。");
  } else {
    mdLines.push(
      `共筛选出 **${reviewUnits.length}** 条需人工确认的记录（完整列表见 \`data/openlist_needs_review.jsonl\`），典型样本如下：`,
      "",
    );
    for (const u of reviewUnits.slice(0, 40)) {
      mdLines.push(
        `- **[\`${u.unit_id}\` | \`${u.naming_rule_id}\` | \`${u.resource_role}\`]** \`${u.files[0].path}\`\n  - 提取标题：\`${u.title_primary ?? "null"}\` | VNDB：\`${u.vndb_id ?? "null"}\` (\`${u.vndb_check_status}\`) | 原因：${u.review_reason ?? `confidence=${u.confidence}`}`,
      );
    }
  }

  const resolvedReport = path.resolve(outReport);
  await fs.writeFile(resolvedReport, `${mdLines.join("\n")}\n`, "utf8");

  return {
    totalCsvRows: manifest.total_csv_rows,
    logicalUnits: mergedUnits.length,
    ignoredRows: ignoredRows.length,
    reviewCount: reviewUnits.length,
    vndbFromFilename,
    vndbApiMatched,
    vndbConflict,
    outputs: {
      jsonl: resolvedJsonl,
      csv: resolvedCsv,
      review: resolvedReview,
      report: resolvedReport,
    },
  };
}

async function main() {
  const { values } = parseArgs({
    args: process.argv.slice(2),
    options: {
      "work-dir": { type: "string" },
      "out-jsonl": { type: "string" },
      "out-csv": { type: "string" },
      "out-review": { type: "string" },
      "out-report": { type: "string" },
      help: { type: "boolean", short: "h", default: false },
    },
    strict: true,
  });

  if (values.help) {
    process.stdout.write(`用法: node scripts/merge-openlist-results.mjs\n`);
    return;
  }

  const summary = await mergeAllResults({
    workDir: values["work-dir"],
    outJsonl: values["out-jsonl"],
    outCsv: values["out-csv"],
    outReview: values["out-review"],
    outReport: values["out-report"],
  });

  process.stdout.write(
    `合并与对账完成:
  原始 CSV 行数对账: ${summary.totalCsvRows} / ${summary.totalCsvRows} (100% 匹配)
  逻辑资源单元总数:  ${summary.logicalUnits}
  旁路系统文件行数:  ${summary.ignoredRows}
  VNDB ID 命中统计:  自带=${summary.vndbFromFilename}, API补齐=${summary.vndbApiMatched}, 冲突=${summary.vndbConflict}
  待人工复核条目数:  ${summary.reviewCount}
  输出文件:
    - ${summary.outputs.jsonl}
    - ${summary.outputs.csv}
    - ${summary.outputs.review}
    - ${summary.outputs.report}
`,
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
    process.stderr.write(`结果合并失败: ${err.message}\n`);
    process.exitCode = 1;
  });
}
