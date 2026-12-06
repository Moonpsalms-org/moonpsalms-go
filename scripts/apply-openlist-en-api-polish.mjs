#!/usr/bin/env node

/**
 * 基于 NextMoe / VNDB / Bangumi 三方 API 实测结果，对 14 条已确认的 uncertain / 偏差记录执行二轮精确收敛，
 * 随后全量校验 18 个分片并重新生成 data/openlist_parsed.{jsonl,csv}、openlist_needs_review.jsonl 与报告。
 */

import fs from "node:fs";
import path from "node:path";
import { validateShardFiles } from "./validate-shard.mjs";
import { mergeAllResults } from "./merge-openlist-results.mjs";

const WORK_DIR = path.resolve("data/openlist_work");
const AUDIT_DIR = path.resolve("data/openlist_en_audit");

const API_GROUNDED_PATCHES = {
  U0763: {
    // NextMoe (#3773) 与 Bangumi (541544) 均确认为 楽園 / 乐园-EDEN，VNDB v55136 无英文名
    title_primary: "乐园-EDEN",
    title_ja: "楽園",
    title_zh: "乐园-EDEN",
    title_en: null,
    needs_review: false,
    review_reason: null,
  },
  U1358: {
    // NextMoe & VNDB 确认为俄语作品 Зимняя Сказка，官方英文名 Winter Tale，中文名 冬日童话
    title_primary: "冬日童话",
    title_ja: null,
    title_zh: "冬日童话",
    title_en: "Wintertale",
    alt_titles: ["Wintertale~冬日童话~"],
  },
  U0135: {
    // VNDB v29814 (olang=en) 与 NextMoe #1212 确认为原生英文视觉小说
    title_primary: "Selene ~Apoptosis~",
    title_ja: null,
    title_zh: null,
    title_en: "Selene ~Apoptosis~",
    needs_review: false,
    review_reason: null,
  },
  U0201: {
    // NextMoe #220309 与 Bangumi 448218 确认官方原名即 MANKI YAGYO
    title_primary: "MANKI YAGYO",
    title_ja: "MANKI YAGYO",
    title_zh: null,
    title_en: "MANKI YAGYO",
    needs_review: false,
    review_reason: null,
  },
  U0292: {
    // NextMoe #221698 与 Bangumi 502967 确认官方拼写即 Black Smith4
    title_primary: "Black Smith4",
    title_ja: "Black Smith4",
    title_zh: null,
    title_en: "Black Smith4",
    needs_review: false,
    review_reason: null,
  },
  U0450: {
    // VNDB v6438 确认 Da Capo 3 R
    needs_review: false,
    review_reason: null,
  },
  U0451: {
    // 与 U0450 统一官方拼写 Da Capo 3 R，原拼写留作 alt_titles
    title_primary: "Da Capo 3 R",
    title_en: "Da Capo 3 R",
    alt_titles: ["Da Capo 3R"],
    needs_review: false,
    review_reason: null,
  },
  U0509: {
    // NextMoe #32651、VNDB v34100、Bangumi 535889 三源一致确认官方英文名含冒号
    title_primary: "Days with Evraco: The Blind witch in Blue Forest",
    title_en: "Days with Evraco: The Blind witch in Blue Forest",
    needs_review: false,
    review_reason: null,
  },
  U0840: {
    // NextMoe #17093、VNDB v12694、Bangumi 121570 三源一致确认官方名 fault - milestone one (olang=ja)
    title_primary: "fault - milestone one",
    title_ja: "fault - milestone one",
    title_zh: null,
    title_en: "fault - milestone one",
    needs_review: false,
    review_reason: null,
  },
  U0878: {
    // NextMoe #274626 与 Bangumi 407589 确认正式标题即 Assassin's Vol.
    needs_review: false,
    review_reason: null,
  },
  U0945: {
    // NextMoe #4496 与 VNDB v29404 确认 Steam 英文发行名即 Suteki na Kanojo no Tsukurikata
    needs_review: false,
    review_reason: null,
  },
  U1726: {
    // VNDB v6458 已核对一致，保留字面英文名并解除复核标记
    needs_review: false,
    review_reason: null,
  },
  U1727: {
    // VNDB v12033 已核对一致，保留字面英文名并解除复核标记
    needs_review: false,
    review_reason: null,
  },
  U3282: {
    // VNDB v548 涵盖 Dies irae ~Amantes amentes~ 发行版，非冲突
    needs_review: false,
    review_reason: null,
  },
  U2665: {
    // API 验证暴露“Solfege～奶茶”直搜会错配到无关合集，标明复核原因
    needs_review: true,
    review_reason: "文件名“Solfege～奶茶”含非官方俗称，2009-11-05 工画堂发售实为 ソルフェージュ ～La finale～，检索时需人工确认。",
  },
  // 非 Steam 组（及 U1145 Steam）中确认为英文译名/海外版名的 11 条回调至 title_en
  U1507: { title_ja: null, title_en: "Princess Maker 1 Refine" },
  U1509: { title_ja: null, title_en: "Princess Maker 2 Refine" },
  U1519: { title_ja: null, title_en: "Princess Maker 3" },
  U1510: { title_ja: null, title_en: "Princess Maker 4" },
  U1511: { title_ja: null, title_en: "Princess Maker 5" },
  U1949: { title_ja: null, title_en: "Go! Go! Nippon!" },
  U1950: { title_ja: null, title_en: "Go! Go! Nippon!" },
  U0477: { title_ja: null, title_en: "Narcissu 10th Anniversary Anthology Project" },
  U1145: { title_ja: null, title_en: "HOBGOB ～Please Save Me～" },
  U1368: { title_ja: null, title_en: "One More Chance" },
  U0947: { title_ja: null, title_en: "NekoMiko" },
};

async function main() {
  const manifest = JSON.parse(fs.readFileSync(path.join(WORK_DIR, "manifest.json"), "utf8"));
  const applied = [];

  for (const shardInfo of manifest.shards) {
    const outPath = path.join(WORK_DIR, "outputs", `shard_${shardInfo.shard_id}.output.jsonl`);
    const records = fs.readFileSync(outPath, "utf8").trim().split("\n").filter(Boolean).map(JSON.parse);
    let changed = false;

    const nextRecords = records.map((rec) => {
      const p = API_GROUNDED_PATCHES[rec.unit_id];
      if (!p) return rec;
      changed = true;
      const updated = { ...rec, ...p };
      applied.push({ unit_id: rec.unit_id, shard_id: shardInfo.shard_id, patch: p });
      return updated;
    });

    if (changed) {
      fs.writeFileSync(outPath, `${nextRecords.map((r) => JSON.stringify(r)).join("\n")}\n`, "utf8");
    }
  }

  fs.writeFileSync(
    path.join(AUDIT_DIR, "api_polish_changes.json"),
    `${JSON.stringify(applied, null, 2)}\n`,
    "utf8",
  );
  console.log(`Applied ${applied.length} API-grounded polish updates.`);

  for (const shardInfo of manifest.shards) {
    const res = await validateShardFiles(shardInfo.shard_id, WORK_DIR);
    if (!res.ok) {
      console.error(`FAIL shard_${shardInfo.shard_id}:`, res.errors.slice(0, 10));
      process.exit(1);
    }
  }
  console.log("All 18 shards passed validate-shard.mjs!");

  await mergeAllResults({ workDir: WORK_DIR });
  console.log("merge-openlist-results.mjs completed cleanly!");
}

main().catch((err) => {
  console.error(err);
  process.exit(1);
});
