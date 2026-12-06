#!/usr/bin/env node

/**
 * 将 data/openlist_en_audit/batch_1..4.patch.jsonl 及协调者仲裁覆盖项合入
 * data/openlist_work/outputs/shard_01..18.output.jsonl，
 * 输出变更明细 data/openlist_en_audit/applied_changes.jsonl，
 * 并调用 validate-shard.mjs 与 merge-openlist-results.mjs 刷新全量产出。
 */

import fs from "node:fs";
import path from "node:path";
import { validateShardFiles } from "./validate-shard.mjs";
import { mergeAllResults } from "./merge-openlist-results.mjs";

const AUDIT_DIR = path.resolve("data/openlist_en_audit");
const WORK_DIR = path.resolve("data/openlist_work");

// 协调者复核后明确的仲裁覆盖（修复少量字段越界或跨批次命名不一致）
const COORDINATOR_OVERRIDES = {
  U0768: {
    // 禁止凭空写入文件名中不存在的中文译名“变态监狱”
    title_primary: "ヘンタイ・プリズン",
    title_ja: "ヘンタイ・プリズン",
    title_zh: null,
    title_en: "HENPRI: HENTAI PRISON",
  },
  U0763: {
    // 保持 title_primary 优先中文译名“乐园”，置空疑似非官方标签 EDEN（待 API 复核）
    title_primary: "乐园",
    title_ja: "楽園",
    title_zh: "乐园",
    title_en: null,
    needs_review: true,
    review_reason: "文件名尾部的 EDEN 未见于 VNDB 预取英文名，已暂置空 title_en，待 API 核验。",
  },
  U0719: {
    // Steam 重制版日文原名与英文名一致
    title_primary: "Fate/stay night REMASTERED",
    title_ja: "Fate/stay night REMASTERED",
    title_zh: null,
    title_en: "Fate/stay night REMASTERED",
  },
  U0975: {
    // 实测确认非两作合集，属第1章外传单作 (v25555)
    naming_rule_id: "R1_DATE_BRAND_STD",
    resource_role: "main",
    is_collection: false,
    included_titles: [],
    needs_review: false,
    review_reason: null,
  },
  U1837: {
    // 与 U0215 对齐为官方写法 eden* PLUS+MOSAIC
    title_primary: "eden* PLUS+MOSAIC",
    title_ja: "eden* PLUS+MOSAIC",
    title_zh: null,
    title_en: "eden* PLUS+MOSAIC",
  },
  U2049: {
    // 规范全角星号 ＊ -> *
    title_en: "Making*Lovers",
  },
  U2784: {
    // アトラク＝ナクア -ATLACH=NACHA- 为 ALICESOFT 1997 日文原名带拉丁读音，非独立英文发行名
    title_primary: "アトラク＝ナクア -ATLACH=NACHA-",
    title_ja: "アトラク＝ナクア -ATLACH=NACHA-",
    title_zh: null,
    title_en: null,
  },
};

function deepEqual(a, b) {
  return JSON.stringify(a) === JSON.stringify(b);
}

async function main() {
  const patchesByUnit = new Map();
  for (let b = 1; b <= 4; b++) {
    const pPath = path.join(AUDIT_DIR, `batch_${b}.patch.jsonl`);
    const lines = fs.readFileSync(pPath, "utf8").trim().split("\n").filter(Boolean);
    for (const line of lines) {
      const obj = JSON.parse(line);
      patchesByUnit.set(obj.unit_id, { ...obj, batch: b });
    }
  }

  const manifest = JSON.parse(fs.readFileSync(path.join(WORK_DIR, "manifest.json"), "utf8"));
  const appliedChanges = [];
  let totalUpdated = 0;

  for (const shardInfo of manifest.shards) {
    const outPath = path.join(WORK_DIR, "outputs", `shard_${shardInfo.shard_id}.output.jsonl`);
    const records = fs.readFileSync(outPath, "utf8").trim().split("\n").filter(Boolean).map(JSON.parse);
    let shardChanged = false;

    const nextRecords = records.map((rec) => {
      const audit = patchesByUnit.get(rec.unit_id);
      const override = COORDINATOR_OVERRIDES[rec.unit_id];
      if (!audit && !override) return rec;

      const patch = {};
      if (audit && (audit.action === "fix" || audit.action === "uncertain") && audit.patch) {
        Object.assign(patch, audit.patch);
      }
      if (override) {
        Object.assign(patch, override);
      }
      if (Object.keys(patch).length === 0) return rec;

      const updated = { ...rec, ...patch };
      // 若将 needs_review 设为 false 且未显式提供 review_reason，不强制清空已有说明除非已覆盖
      if (updated.needs_review === true && (!updated.review_reason || !updated.review_reason.trim())) {
        updated.review_reason = audit?.reason ?? "待复核";
      }

      // 记录实际发生变化的字段
      const diff = {};
      for (const key of Object.keys(patch)) {
        if (!deepEqual(rec[key], updated[key])) {
          diff[key] = { before: rec[key], after: updated[key] };
        }
      }
      if (Object.keys(diff).length === 0) return rec;

      shardChanged = true;
      totalUpdated += 1;
      appliedChanges.push({
        unit_id: rec.unit_id,
        shard_id: shardInfo.shard_id,
        batch: audit?.batch ?? null,
        action: audit?.action ?? "coordinator_override",
        issue_type: audit?.issue_type ?? "coordinator_override",
        confidence: audit?.confidence ?? "high",
        reason: audit?.reason ?? "coordinator override",
        coordinator_overridden: Boolean(override),
        before: {
          title_primary: rec.title_primary,
          title_ja: rec.title_ja,
          title_zh: rec.title_zh,
          title_en: rec.title_en,
          resource_role: rec.resource_role,
          edition_tags: rec.edition_tags,
          needs_review: rec.needs_review,
        },
        after: {
          title_primary: updated.title_primary,
          title_ja: updated.title_ja,
          title_zh: updated.title_zh,
          title_en: updated.title_en,
          resource_role: updated.resource_role,
          edition_tags: updated.edition_tags,
          needs_review: updated.needs_review,
        },
        diff,
      });

      return updated;
    });

    if (shardChanged) {
      fs.writeFileSync(
        outPath,
        `${nextRecords.map((r) => JSON.stringify(r)).join("\n")}\n`,
        "utf8",
      );
    }
  }

  fs.writeFileSync(
    path.join(AUDIT_DIR, "applied_changes.jsonl"),
    `${appliedChanges.map((c) => JSON.stringify(c)).join("\n")}\n`,
    "utf8",
  );
  console.log(`Applied ${totalUpdated} record updates across 18 shards.`);

  // 逐分片执行门禁校验
  let failedShards = 0;
  for (const shardInfo of manifest.shards) {
    const res = await validateShardFiles(shardInfo.shard_id, WORK_DIR);
    if (!res.ok) {
      failedShards += 1;
      console.error(`FAIL shard_${shardInfo.shard_id}:`, res.errors.slice(0, 10));
    }
  }
  if (failedShards > 0) {
    process.exit(1);
  }
  console.log("All 18 shards passed validate-shard.mjs!");

  // 合并刷新最终表
  await mergeAllResults({ workDir: WORK_DIR });
  console.log("merge-openlist-results.mjs completed cleanly!");
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
