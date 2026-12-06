#!/usr/bin/env node

/**
 * OpenList CSV 预处理、VNDB 已知 ID 预拉取与 Orca 分片任务生成脚本。
 *
 * 输入: data/openlist_files.csv
 * 输出:
 *   - data/openlist_work/units_index.json           全量逻辑单元与原始文件映射索引
 *   - data/openlist_work/ignored_rows.jsonl         纯系统占位与目录 README 记录
 *   - data/openlist_work/vndb_prefetch.json         文件名已含 [v数字] 的批量预取元数据
 *   - data/openlist_work/shards/shard_XX.input.jsonl 按父目录聚簇切分的待识别输入
 *   - data/openlist_work/specs/shard_XX.spec.md     供 Orca worker-start --spec-file 调用的任务说明
 *   - data/openlist_work/manifest.json              分片清单摘要
 */

import { realpathSync } from "node:fs";
import fs from "node:fs/promises";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { parseArgs } from "node:util";

import {
  CONFIDENCE_LEVELS,
  LOCALIZATION_TYPES,
  NAMING_RULE_IDS,
  PACK_FORMATS,
  PLATFORM_SOURCES,
  RESOURCE_ROLES,
  TITLE_SOURCES,
  VNDB_CHECK_STATUSES,
  VNDB_ID_SOURCES,
} from "./validate-shard.mjs";
import {
  DEFAULT_WORK_DIR,
  fetchVnByIds,
  savePrefetchDictionary,
} from "./vndb-lookup.mjs";

const DEFAULT_CSV = "data/openlist_files.csv";
const DEFAULT_SHARD_SIZE = 190;

export function parseRfc4180Csv(csvText) {
  const rows = [];
  let row = [];
  let field = "";
  let inQuotes = false;

  for (let i = 0; i < csvText.length; i += 1) {
    const ch = csvText[i];
    if (inQuotes) {
      if (ch === '"') {
        if (csvText[i + 1] === '"') {
          field += '"';
          i += 1;
        } else {
          inQuotes = false;
        }
      } else {
        field += ch;
      }
    } else if (ch === '"') {
      inQuotes = true;
    } else if (ch === ",") {
      row.push(field);
      field = "";
    } else if (ch === "\n") {
      row.push(field);
      rows.push(row);
      row = [];
      field = "";
    } else if (ch !== "\r") {
      field += ch;
    }
  }
  if (field.length > 0 || row.length > 0) {
    row.push(field);
    rows.push(row);
  }
  return rows;
}

function parsePartArchiveInfo(fileName) {
  // 匹配 .part01.rar / .part1.rar / _part1.rar / .7z.001
  let match = fileName.match(/^(.+?)\.part0*(\d+)\.(rar|7z|zip)$/i);
  if (match) {
    return {
      baseStem: match[1],
      partNo: Number(match[2]),
      ext: `.${match[3].toLowerCase()}`,
      stemWithExt: `${match[1]}.${match[3].toLowerCase()}`,
    };
  }
  match = fileName.match(/^(.+?)_part0*(\d+)\.(rar|7z|zip)$/i);
  if (match) {
    return {
      baseStem: match[1],
      partNo: Number(match[2]),
      ext: `.${match[3].toLowerCase()}`,
      stemWithExt: `${match[1]}.${match[3].toLowerCase()}`,
    };
  }
  match = fileName.match(/^(.+?\.(?:7z|zip|rar))\.0*(\d+)$/i);
  if (match) {
    return {
      baseStem: match[1].replace(/\.(?:7z|zip|rar)$/i, ""),
      partNo: Number(match[2]),
      ext: match[1].match(/\.(?:7z|zip|rar)$/i)[0].toLowerCase(),
      stemWithExt: match[1],
    };
  }
  return null;
}

function normalizeSixDigitDate(yymmdd) {
  if (!/^\d{6}$/.test(yymmdd)) {
    return null;
  }
  const yy = Number(yymmdd.slice(0, 2));
  const mm = Number(yymmdd.slice(2, 4));
  const dd = Number(yymmdd.slice(4, 6));
  if (mm < 1 || mm > 12 || dd < 0 || dd > 31) {
    return null;
  }
  const fullYear = yy <= 35 ? 2000 + yy : 1900 + yy;
  const mmStr = String(mm).padStart(2, "0");
  if (dd === 0) {
    return `${fullYear}-${mmStr}`;
  }
  return `${fullYear}-${mmStr}-${String(dd).padStart(2, "0")}`;
}

export function extractSurfaceHints(stemName) {
  let working = stemName;
  const prefixTags = [];

  // 提取前置 (18禁ゲーム)、(無修正)、[Archive] 等分类标记
  while (true) {
    const parenMatch = working.match(/^\(([^)]{1,20})\)\s*/);
    if (parenMatch) {
      prefixTags.push(parenMatch[1]);
      working = working.slice(parenMatch[0].length);
      continue;
    }
    const archiveMatch = working.match(/^\[(Archive|合集|旧作)\]\s*/i);
    if (archiveMatch) {
      prefixTags.push(archiveMatch[1]);
      working = working.slice(archiveMatch[0].length);
      continue;
    }
    break;
  }

  let dateRaw = null;
  let dateIsoHint = null;
  let brandHint = null;
  let syntaxAnomaly = null;

  // 标准 [YYMMDD][Brand] 或 [YYMMDD] [Brand]，兼容漏右括号如 [250509[Confiture]
  const stdDateBrand = working.match(/^\[(\d{6})\]\s*\[([^\]]+)\]\s*/);
  const brokenDateBrand = !stdDateBrand
    ? working.match(/^\[(\d{6})\[([^\]]+)\]\s*/)
    : null;

  if (stdDateBrand) {
    dateRaw = stdDateBrand[1];
    dateIsoHint = normalizeSixDigitDate(dateRaw);
    brandHint = stdDateBrand[2];
  } else if (brokenDateBrand) {
    dateRaw = brokenDateBrand[1];
    dateIsoHint = normalizeSixDigitDate(dateRaw);
    brandHint = brokenDateBrand[2];
    syntaxAnomaly = "missing_closing_bracket_after_date";
  } else {
    const onlyDate = working.match(/^\[(\d{6})\]\s*/);
    if (onlyDate) {
      dateRaw = onlyDate[1];
      dateIsoHint = normalizeSixDigitDate(dateRaw);
    } else {
      const onlyBrand = working.match(/^\[([^\]]{1,40})\]\s+/);
      if (onlyBrand && !/^v\d+$/i.test(onlyBrand[1])) {
        brandHint = onlyBrand[1];
      }
    }
  }

  const vndbMatch = stemName.match(/\[v(\d+)\]/i);
  const filenameVndbId = vndbMatch ? `v${vndbMatch[1]}` : null;
  const isVndbNodata = /\[NODATA\]/i.test(stemName);
  const hasFilesTag = /\(files\)/i.test(stemName);

  const curlyGroups = [...stemName.matchAll(/\{([^}]+)\}/g)].map((m) => m[1]);
  const extMatch = stemName.match(/(\.[a-zA-Z0-9]{1,10})$/);
  const ext = extMatch ? extMatch[1].toLowerCase() : "";

  return {
    ext,
    prefix_tags: prefixTags,
    date_raw: dateRaw,
    date_iso_hint: dateIsoHint,
    brand_hint: brandHint,
    filename_vndb_id: filenameVndbId,
    is_vndb_nodata: isVndbNodata,
    has_files_tag: hasFilesTag,
    curly_groups: curlyGroups,
    syntax_anomaly: syntaxAnomaly,
  };
}

function classifyBypassSystemRow(name) {
  if (/^readme\.md$/i.test(name)) {
    return { resource_role: "doc", reason: "directory_readme" };
  }
  if (/\.bzempty$/i.test(name)) {
    return { resource_role: "ignore", reason: "b2_empty_placeholder" };
  }
  return null;
}

function buildWorkerSpecMarkdown(shardId, unitCount) {
  return `# OpenList 文件清单结构化识别任务 (分片 shard_${shardId})

## 任务目标
读取输入分片 \`data/openlist_work/shards/shard_${shardId}.input.jsonl\`（共 **${unitCount}** 条逻辑资源单元），将每条记录的文件名与目录上下文拆解为标准结构化字段，写入 \`data/openlist_work/outputs/shard_${shardId}.output.jsonl\`，并运行门禁校验脚本通过验收。

## 严格的读写与操作边界
1. **只读输入**：\`data/openlist_work/shards/shard_${shardId}.input.jsonl\`。
2. **独占写入**：\`data/openlist_work/outputs/shard_${shardId}.output.jsonl\`（可使用你自己的临时分段文件如 \`data/openlist_work/outputs/shard_${shardId}.part1.jsonl\` 辅助合并后清理，严禁修改任何其他分片文件或仓库源码）。
3. **禁止使用 Shell Heredoc (\`<<\` / \`<<<\`)**：写文件请直接使用内置文件写入工具或 Node 脚本，避免终端挂起。
4. **分段写出防止超长截断**：本分片共 ${unitCount} 条，建议按每次 60～80 条分批生成并合并为完整的 \`shard_${shardId}.output.jsonl\`（JSONL 格式，每行一个紧凑 JSON 对象，共 ${unitCount} 行）。

## 按需调用 VNDB 查询工具的规则
输入中自带 \`[v数字]\` 的条目已在 \`vndb_prefetched\` 字段提供官方元数据，**直接比对即可，不要重复请求网络**。
仅当遇到以下 3 种情况时，通过命令行调用受控脚本 \`node scripts/vndb-lookup.mjs\`（内置缓存与限流，单次命令可传多个 \`--search\`）：
- 包名仅为英文、罗马音或缩写（如 \`kurokamigakuen_china\`、\`MemoriesoffIFFD\`），且父目录也缺少日文原名；
- 标题区“日文原名 + 空格 + 中文译名”连写，且原名自身含空格或英文单词，无法确定原名与译名的切分边界；
- 短标题（如 \`ONE\`、\`ひまわり\`）存在多部同名异作，需结合年份或会社核实。

调用示例：
\`\`\`bash
node scripts/vndb-lookup.mjs --search "黒髪学園" --search "Memories Off Innocent Fille"
\`\`\`

## 字段提取与命名规则判定规范

每行输出 JSON 必须包含以下全部字段（类型与枚举值受 \`validate-shard.mjs\` 强制检查）：

\`\`\`json
{
  "unit_id": "U0001",
  "naming_rule_id": "R1_DATE_BRAND_STD",
  "title_source": "name",
  "title_primary": "シュヴァリエ・ヒストリエ",
  "title_ja": "シュヴァリエ・ヒストリエ",
  "title_zh": null,
  "title_en": null,
  "alt_titles": [],
  "is_collection": false,
  "included_titles": [],
  "brand_raw": "PICOPICOSOFT",
  "release_date_raw": "221022",
  "release_date": "2022-10-22",
  "resource_role": "main",
  "languages": ["zh-Hans"],
  "localization_type": "fan_zh",
  "localization_groups": [],
  "platform_or_source": "pc",
  "pack_format": "files",
  "game_version": null,
  "edition_tags": ["完全版"],
  "censorship_tags": [],
  "filename_vndb_id": null,
  "vndb_id": null,
  "vndb_id_source": "none",
  "vndb_check_status": "not_checked",
  "vndb_official_title": null,
  "confidence": "high",
  "needs_review": false,
  "review_reason": null
}
\`\`\`

### 枚举值定义
- \`naming_rule_id\`：${NAMING_RULE_IDS.map((x) => `\`"${x}"\``).join(" | ")}
  - \`R1_DATE_BRAND_STD\`：以 \`[YYMMDD][会社]\` 开头，单语种标题 + 版本/汉化后缀
  - \`R2_PREFIX_TAG_DATE_BRAND\`：带前置 \`(18禁ゲーム)\`/\`(無修正)\`/\`[Archive]\` 等标签 + \`[YYMMDD][会社]\`
  - \`R3_DATE_BRAND_DUAL_TITLE\`：\`[YYMMDD][会社]\` 后同时连写“日文原名 + 空格 + 中文译名”（常出现在 2025 与 Cloudflare/2026）
  - \`R4_BRAND_NO_DATE\`：仅有 \`[会社]\` 前缀、无 \`[YYMMDD]\` 日期段
  - \`R5_DIR_CONTEXT_SUBFILE\`：主标题/会社位于父目录 \`dir\`，当前文件是英文/罗马音包名、多语种分包（\`CHS\`/\`CHT\`/\`JP\`）或 CD/特典/存档
  - \`R6_PLAIN_TITLE_ONLY\`：无日期无会社前缀，文件名直接是游戏名（如 \`秋之回忆2 雪萤篇.rar\`）
  - \`R7_COLLECTION_PACK\`：单压缩包内含多部作品的合集包（\`is_collection: true\`，并在 \`included_titles\` 列出子作品）
  - \`R8_ANOMALY\`：语法残缺（如漏写右括号 \`[250509[Confiture]\`）、缺包说明文本（\`(未放流).txt\`/\`(缺少).txt\`）或其他异形格式
- \`title_source\`：${TITLE_SOURCES.map((x) => `\`"${x}"\``).join(" | ")}
- \`resource_role\`：${RESOURCE_ROLES.map((x) => `\`"${x}"\``).join(" | ")}
- \`localization_type\`：${LOCALIZATION_TYPES.map((x) => `\`"${x}"\``).join(" | ")}
- \`platform_or_source\`：${PLATFORM_SOURCES.map((x) => `\`"${x}"\``).join(" | ")}
- \`pack_format\`：${PACK_FORMATS.map((x) => `\`"${x}"\``).join(" | ")}（含 \`(files)\` 填 \`"files"\`，缺包 txt/pdf 填 \`"notice_or_doc"\`，其余常规压缩包填 \`"archive"\`）
- \`vndb_id_source\`：${VNDB_ID_SOURCES.map((x) => `\`"${x}"\``).join(" | ")}
- \`vndb_check_status\`：${VNDB_CHECK_STATUSES.map((x) => `\`"${x}"\``).join(" | ")}
- \`confidence\`：${CONFIDENCE_LEVELS.map((x) => `\`"${x}"\``).join(" | ")}

### 核心提取铁律
1. **严禁篡改字面标题**：\`title_ja\`、\`title_zh\`、\`title_en\` 只能从 \`stem_name\` 或 \`dir\` 原文字面切分（去掉日期、会社、\`steam版\`、\`中国語版\`、\`DL版\`、\`[汉化]\`、\`[官中]\`、\`(files)\`、\`{汉化组}\`、\`[汉化组]\`、\`[v数字]\`、\`[NODATA]\` 及文件扩展名），保留作品本身的副标题与篇章号；VNDB 查到的官方标准名只能填入 \`vndb_official_title\`，不可反写污染字面字段。
2. **\`title_primary\` 选择优先级**：优先填干净的中文译名（若原串含中文名），否则填日文原名，仅有英文名时填英文名；绝不能残留 \`.rar\`、\`(files)\` 或 \`[v12345]\`。
3. **汉化组拆分**：如 \`{X'moe汉化组×jyxjyx1234／ALyCE移植}\` 应按 \`×\`、\`／\`、\`&\` 拆分为数组 \`["X'moe汉化组", "jyxjyx1234", "ALyCE移植"]\`；若目录路径明确写了“汉化版 / 官中会社合集 / 汉化新增”而文件名未标 \`[生肉]\`，\`languages\` 应包含 \`"zh-Hans"\`。
4. **锁定 \`filename_vndb_id\`**：必须与输入 \`hints.filename_vndb_id\` 完全一致。若输入有 \`vndb_prefetched\`，核对其标题/会社：一致则 \`vndb_id = filename_vndb_id\`、\`vndb_id_source = "filename"\`、\`vndb_check_status = "verified_match"\`、填入 \`vndb_official_title\`（优先取 \`alttitle || title\`）；若明显标错作品，设 \`vndb_check_status = "conflict"\`、\`needs_review = true\` 并在 \`review_reason\` 说明。若输入标了 \`[NODATA]\`，设 \`vndb_id_source = "nodata_marked"\`。
5. **诚实标记复核项**：合集包、括号语法残缺、缩写不确定、同名消歧不确定、缺包占位文本或 VNDB 冲突时，将 \`needs_review\` 设为 \`true\` 并写清 \`review_reason\`。

## 完成与验收门禁（必须执行）
写入完成后，必须运行以下命令：
\`\`\`bash
node scripts/validate-shard.mjs --shard ${shardId}
\`\`\`
- 若报错，根据提示定位具体行号与字段修复，直至输出 \`VALIDATED OK: shard_${shardId}\`。
- 校验通过后，清理你创建的任何临时分段文件（保留 \`shard_${shardId}.output.jsonl\` 与 \`shard_${shardId}.validated.json\`），最后按调度指令调用 \`worker_done\` 汇报本分片统计结果与典型特殊样本。

Placement: this machine (local), current workspace.
`;
}

export async function runPreprocess({
  csvPath = DEFAULT_CSV,
  workDir = DEFAULT_WORK_DIR,
  targetShardSize = DEFAULT_SHARD_SIZE,
  skipVndbPrefetch = false,
} = {}) {
  const resolvedCsv = path.resolve(csvPath);
  const resolvedWork = path.resolve(workDir);
  const shardsDir = path.join(resolvedWork, "shards");
  const outputsDir = path.join(resolvedWork, "outputs");
  const specsDir = path.join(resolvedWork, "specs");

  await fs.mkdir(shardsDir, { recursive: true });
  await fs.mkdir(outputsDir, { recursive: true });
  await fs.mkdir(specsDir, { recursive: true });

  const rawCsv = await fs.readFile(resolvedCsv, "utf8");
  const parsed = parseRfc4180Csv(rawCsv);
  if (parsed.length === 0) {
    throw new Error(`CSV 文件为空: ${resolvedCsv}`);
  }

  const header = parsed[0];
  if (header[0] !== "path" || header[1] !== "name") {
    throw new Error(`CSV 表头不符合预期 (path,name,page_url): ${header.join(",")}`);
  }

  const fileRows = [];
  for (let i = 1; i < parsed.length; i += 1) {
    const r = parsed[i];
    if (!r || (r.length === 1 && r[0] === "")) continue;
    const [fullPath, name, pageUrl = ""] = r;
    const dir = fullPath.slice(0, fullPath.length - name.length - 1) || "/";
    fileRows.push({
      row_id: fileRows.length + 1,
      dir,
      path: fullPath,
      name,
      page_url: pageUrl,
    });
  }

  const ignoredRows = [];
  const candidateRows = [];

  for (const row of fileRows) {
    const bypass = classifyBypassSystemRow(row.name);
    if (bypass) {
      ignoredRows.push({
        ...row,
        resource_role: bypass.resource_role,
        ignore_reason: bypass.reason,
      });
    } else {
      candidateRows.push(row);
    }
  }

  // 统计同一 (dir, stemWithExt) 出现次数，仅当 >= 2 卷或显式 part1 时按多分卷折叠
  const partGroupCounts = new Map();
  for (const row of candidateRows) {
    const pInfo = parsePartArchiveInfo(row.name);
    if (pInfo) {
      const key = `${row.dir}\0${pInfo.stemWithExt.toLowerCase()}`;
      partGroupCounts.set(key, (partGroupCounts.get(key) ?? 0) + 1);
    }
  }

  const unitMap = new Map();
  const orderedUnits = [];

  for (const row of candidateRows) {
    const pInfo = parsePartArchiveInfo(row.name);
    const groupKey = pInfo
      ? `${row.dir}\0${pInfo.stemWithExt.toLowerCase()}`
      : null;
    const isMultiPart =
      pInfo && (partGroupCounts.get(groupKey) >= 2 || pInfo.partNo === 1);

    if (isMultiPart) {
      let unit = unitMap.get(groupKey);
      if (!unit) {
        unit = {
          dir: row.dir,
          representative_name: row.name,
          stem_name: pInfo.stemWithExt,
          is_multipart: true,
          files: [],
        };
        unitMap.set(groupKey, unit);
        orderedUnits.push(unit);
      }
      unit.files.push({
        row_id: row.row_id,
        part_no: pInfo.partNo,
        path: row.path,
        name: row.name,
        page_url: row.page_url,
      });
    } else {
      orderedUnits.push({
        dir: row.dir,
        representative_name: row.name,
        stem_name: row.name,
        is_multipart: false,
        files: [
          {
            row_id: row.row_id,
            part_no: 1,
            path: row.path,
            name: row.name,
            page_url: row.page_url,
          },
        ],
      });
    }
  }

  for (let i = 0; i < orderedUnits.length; i += 1) {
    const u = orderedUnits[i];
    u.files.sort((a, b) => a.part_no - b.part_no || a.row_id - b.row_id);
    if (u.files.length === 1) {
      u.is_multipart = false;
    }
    u.representative_name = u.files[0].name;
    u.unit_id = `U${String(i + 1).padStart(4, "0")}`;
    u.part_count = u.files.length;
    u.hints = extractSurfaceHints(u.stem_name);
  }

  // 批量预拉取文件名已携带的 VNDB ID
  const explicitVndbIds = orderedUnits
    .map((u) => u.hints.filename_vndb_id)
    .filter(Boolean);

  let prefetchedMap = new Map();
  if (!skipVndbPrefetch && explicitVndbIds.length > 0) {
    process.stderr.write(
      `正在向 VNDB API 批量预拉取 ${new Set(explicitVndbIds).size} 个唯一显式 ID...\n`,
    );
    prefetchedMap = await fetchVnByIds(explicitVndbIds, {
      workDir: resolvedWork,
      noNetwork: false,
    });
    await savePrefetchDictionary(prefetchedMap, resolvedWork);
    process.stderr.write(`VNDB 预拉取完成，命中 ${prefetchedMap.size} 个条目。\n`);
  } else if (explicitVndbIds.length > 0) {
    prefetchedMap = await fetchVnByIds(explicitVndbIds, {
      workDir: resolvedWork,
      noNetwork: true,
    });
  }

  // 按 dir 分组，确保游戏专属子目录（<= 50 个单元）绝不被跨分片切断
  const dirGroups = [];
  for (const unit of orderedUnits) {
    const last = dirGroups[dirGroups.length - 1];
    if (last && last.dir === unit.dir) {
      last.units.push(unit);
    } else {
      dirGroups.push({ dir: unit.dir, units: [unit] });
    }
  }

  const shards = [];
  let currentShard = [];

  const flushShard = () => {
    if (currentShard.length > 0) {
      shards.push(currentShard);
      currentShard = [];
    }
  };

  for (const group of dirGroups) {
    if (group.units.length <= 50) {
      if (
        currentShard.length > 0 &&
        currentShard.length + group.units.length > targetShardSize + 25
      ) {
        flushShard();
      }
      currentShard.push(...group.units);
      if (currentShard.length >= targetShardSize) {
        flushShard();
      }
    } else {
      // 超大平铺分类目录允许按 targetShardSize 切块
      for (const u of group.units) {
        currentShard.push(u);
        if (currentShard.length >= targetShardSize) {
          flushShard();
        }
      }
    }
  }
  flushShard();

  // 清理旧的 shard 输入与 spec（保留已有通过校验的 outputs 以支持断点续跑）
  const existingShardFiles = await fs.readdir(shardsDir);
  for (const f of existingShardFiles) {
    if (f.endsWith(".input.jsonl")) {
      await fs.unlink(path.join(shardsDir, f));
    }
  }
  const existingSpecs = await fs.readdir(specsDir);
  for (const f of existingSpecs) {
    if (f.endsWith(".spec.md")) {
      await fs.unlink(path.join(specsDir, f));
    }
  }

  const shardSummaries = [];
  for (let idx = 0; idx < shards.length; idx += 1) {
    const shardId = String(idx + 1).padStart(2, "0");
    const shardUnits = shards[idx];

    const inputLines = shardUnits.map((u) => {
      const fnVndb = u.hints.filename_vndb_id;
      return JSON.stringify({
        unit_id: u.unit_id,
        dir: u.dir,
        name: u.representative_name,
        stem_name: u.stem_name,
        is_multipart: u.is_multipart,
        part_count: u.part_count,
        hints: u.hints,
        vndb_prefetched: fnVndb ? (prefetchedMap.get(fnVndb) ?? null) : null,
      });
    });

    const inputFilePath = path.join(shardsDir, `shard_${shardId}.input.jsonl`);
    const specFilePath = path.join(specsDir, `shard_${shardId}.spec.md`);

    await fs.writeFile(inputFilePath, `${inputLines.join("\n")}\n`, "utf8");
    await fs.writeFile(
      specFilePath,
      buildWorkerSpecMarkdown(shardId, shardUnits.length),
      "utf8",
    );

    shardSummaries.push({
      shard_id: shardId,
      unit_count: shardUnits.length,
      first_unit_id: shardUnits[0].unit_id,
      last_unit_id: shardUnits[shardUnits.length - 1].unit_id,
      input_file: path.relative(process.cwd(), inputFilePath),
      spec_file: path.relative(process.cwd(), specFilePath),
      output_file: path.relative(
        process.cwd(),
        path.join(outputsDir, `shard_${shardId}.output.jsonl`),
      ),
    });
  }

  // 保存本地完整索引与已旁路系统文件记录
  const unitsIndexPath = path.join(resolvedWork, "units_index.json");
  await fs.writeFile(
    unitsIndexPath,
    `${JSON.stringify(orderedUnits, null, 2)}\n`,
    "utf8",
  );

  const ignoredPath = path.join(resolvedWork, "ignored_rows.jsonl");
  await fs.writeFile(
    ignoredPath,
    ignoredRows.length > 0
      ? `${ignoredRows.map((r) => JSON.stringify(r)).join("\n")}\n`
      : "",
    "utf8",
  );

  const manifest = {
    generated_at: new Date().toISOString(),
    source_csv: path.relative(process.cwd(), resolvedCsv),
    total_csv_rows: fileRows.length,
    ignored_system_rows: ignoredRows.length,
    logical_units: orderedUnits.length,
    multipart_units: orderedUnits.filter((u) => u.is_multipart).length,
    explicit_vndb_rows: explicitVndbIds.length,
    unique_explicit_vndb_ids: new Set(explicitVndbIds).size,
    prefetched_vndb_entries: prefetchedMap.size,
    shard_count: shardSummaries.length,
    shards: shardSummaries,
  };

  const manifestPath = path.join(resolvedWork, "manifest.json");
  await fs.writeFile(
    manifestPath,
    `${JSON.stringify(manifest, null, 2)}\n`,
    "utf8",
  );

  return manifest;
}

async function main() {
  const { values } = parseArgs({
    args: process.argv.slice(2),
    options: {
      csv: { type: "string" },
      "work-dir": { type: "string" },
      "shard-size": { type: "string" },
      "skip-vndb-prefetch": { type: "boolean", default: false },
      help: { type: "boolean", short: "h", default: false },
    },
    strict: true,
  });

  if (values.help) {
    process.stdout.write(
      `用法: node scripts/openlist-preprocess.mjs [--csv data/openlist_files.csv] [--shard-size 190] [--skip-vndb-prefetch]\n`,
    );
    return;
  }

  const shardSize = values["shard-size"]
    ? Number(values["shard-size"])
    : DEFAULT_SHARD_SIZE;
  const manifest = await runPreprocess({
    csvPath: values.csv ?? DEFAULT_CSV,
    workDir: values["work-dir"] ?? DEFAULT_WORK_DIR,
    targetShardSize: shardSize,
    skipVndbPrefetch: Boolean(values["skip-vndb-prefetch"]),
  });

  process.stdout.write(
    `预处理完成:
  原始 CSV 总行数:   ${manifest.total_csv_rows}
  旁路系统杂项行数:   ${manifest.ignored_system_rows}
  合并后逻辑资源单元: ${manifest.logical_units} (其中多分卷包 ${manifest.multipart_units} 个)
  显式自带 VNDB ID:  ${manifest.explicit_vndb_rows} 条 (${manifest.unique_explicit_vndb_ids} 个唯一 ID, 已预取 ${manifest.prefetched_vndb_entries} 个)
  生成分片数量:       ${manifest.shard_count} 个 (位于 data/openlist_work/shards/ 与 specs/)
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
    process.stderr.write(`预处理失败: ${err.message}\n`);
    process.exitCode = 1;
  });
}
