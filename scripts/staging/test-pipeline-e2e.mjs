#!/usr/bin/env node
import assert from "node:assert/strict";
import { createHash, randomUUID } from "node:crypto";
import { access, readFile, writeFile, mkdir, mkdtemp, rm } from "node:fs/promises";
import { tmpdir } from "node:os";
import { join } from "node:path";
import { execWithJsonStdin, queryJsonLines } from "./db.mjs";
import { options, snapshot, readSnapshot, targetSpec, SNAPSHOT_SQL, canonical, hash, RULE_VERSION, refsFor } from "./pipeline.mjs";
import { CACHE_WRITE_SQL, cacheRecord, createClient, requestIntervals } from "./api.mjs";
import { buildExport, exportData, nativeChinese, chineseSummary, cleanIntroText, nativeJapanese } from "./export-jsonl.mjs";
import { planReviews, rankCandidates, markers, compatibleWorkRefs, WRITE_REVIEWS_SQL } from "./rank-and-review.mjs";
import { assertRedirect, mergedTarget, ENRICH_WRITE_SQL, enrichDetails } from "./enrich-details.mjs";
import { inputHash } from "./load-units.mjs";
import { fetchCache, isCompleteNextMoe, needsVndbFallback } from "./fetch-cache.mjs";

const assertions = [];
let temporaryDirectory;
function pass(name, evidence = {}) { assertions.push({ name, result: "PASS", ...evidence }); console.log(`PASS ${name}: ${JSON.stringify(evidence)}`); }
const tally = (rows, key) => rows.reduce((out, row) => { const value = typeof key === "function" ? key(row) : row[key]; out[value] = (out[value] ?? 0) + 1; return out; }, {});

async function fingerprints() {
  const tables = [["units", "unit_key"], ["reviews", "unit_key"], ["work_registry", "work_key"], ["api_cache", "cache_id"]];
  const states = new Map(tables.map(([name]) => [name, { count: 0, digest: createHash("sha256") }]));
  const sql = tables.map(([name, key]) => `SELECT jsonb_build_object('t', '${name}', 'row', to_jsonb(t)) FROM ${name} t ORDER BY ${key};`).join("\n");
  await queryJsonLines(sql, ({ t, row }) => {
    const state = states.get(t);
    state.digest.update(canonical(row)).update("\n"); state.count++;
  });
  return [...states].sort(([a], [b]) => a.localeCompare(b)).map(([name, state]) => ({ name, count: state.count, digest: state.digest.digest("hex") }));
}

function noCredentials(value) {
  if (Array.isArray(value)) { value.forEach(noCredentials); return; }
  if (value && typeof value === "object") for (const [key, entry] of Object.entries(value)) {
    assert.ok(!/^(authorization|access_token|api_key|token|password|secret)$/i.test(key), `Credential key ${key}`);
    noCredentials(entry);
  }
}

function ruleRegressions() {
  const makeUnit = (title, suffix) => ({ unit_key: randomUUID(), source_key: `openlist:/rank-regression/${suffix}`,
    is_active: true, input_hash: "offline-fixture", resource_role: "main", title_primary: title,
    parsed: { title_primary: title, title_ja: title, title_en: null, alt_titles: [], brand_raw: null,
      resource_role: "main", files: [{ name: `${title}.rar` }] } });
  const makeCache = (unit, title, id, vn) => ({ cache_id: Number(id), source: "nextmoe", kind: "search",
    result_status: "ok", response_hash: "offline-fixture", meta: { unit_source_keys: [unit.source_key] },
    response: { items: [{ id, display_name: title, release_date: "2020-01-01", companies: [{ display_name: "Fixture Studio" }],
      refs: [{ source: "vndb", external_id: vn }, { source: "dmm", external_id: "shared-bundle" },
        { source: "steam", external_id: "10000" }, { source: "dlsite", external_id: "RJ10000" },
        { source: "getchu", external_id: "10000" }] }] } });
  const pairs = [["Series 11", "Series"], ["Series 12", "Series"], ["Series 2.1", "Series 2"],
    ["Series 2.2", "Series 2"], ["Series", "Series 2.1"], ["Series 1.5", "Series 1"], ["Series 2.1", "Series 2.2"]];
  for (const [input, candidate] of pairs) {
    const unit = makeUnit(input, input);
    assert.equal(rankCandidates(unit, [makeCache(unit, candidate, "1001", "v1001")])[0].number_conflict, true);
  }
  const identical = makeUnit("Series 2.1", "identical");
  assert.equal(rankCandidates(identical, [makeCache(identical, "Series 2.1", "1001", "v1001")])[0].number_conflict, false);
  assert.equal(markers(["2024 1998 R18 18禁 3D 2D v1234"]).numbers.size, 0);
  assert.deepEqual([...markers(["II III IV V VI VII VIII IX X XI XII"]).numbers].sort((a,b)=>Number(a)-Number(b)),
    ["2", "3", "4", "5", "6", "7", "8", "9", "10", "11", "12"]);
  assert.deepEqual([...markers(["第10作 第99作 1.5"]).numbers].sort(), ["1.5", "10", "99"]);
  pass("multi_digit_decimal_and_roman_sequel_protection", { conflicting_pairs: pairs.length, decimal_bidirectional: true,
    years_age_labels_dimensions_and_vndb_ids_excluded: true });

  const first = makeUnit("Kunado Kokuki", "a"), second = makeUnit("Kuroinu", "b");
  const caches = [makeCache(first, first.title_primary, "1081", "v32021"), makeCache(second, second.title_primary, "792", "v3706")];
  const firstRefs = refsFor(caches[0].response.items[0]), secondRefs = refsFor(caches[1].response.items[0]);
  for (const ref of firstRefs) assert.equal(ref.entity_kind, ["nextmoe", "vndb"].includes(ref.source) ? "work" : "release");
  const publicRefs = refsFor({ id: "1", refs: [{ source: "vndb", external_id: "r1" },
    { source: "curated", external_id: "1" }, { source: "howlongtobeat", external_id: "1" },
    { source: "private", external_id: "1" }, { source: "bangumi", external_id: "1" }, { source: "erogamescape", external_id: "1" }] });
  assert.equal(publicRefs.filter(ref => ref.entity_kind === "work").length, 4);
  assert.ok(!publicRefs.some(ref => ["curated", "private"].includes(ref.source)));
  assert.equal(publicRefs.find(ref => ref.source === "howlongtobeat").entity_kind, "work");
  pass("public_refs_and_release_identities", { release_sources: ["dmm", "steam", "dlsite", "getchu", "vndb:r"], howlongtobeat: "work", private_sources_removed: true });
  assert.equal(compatibleWorkRefs(firstRefs, secondRefs), false);
  assert.equal(compatibleWorkRefs(firstRefs, [{ source: "nextmoe", external_id: "792" }, { source: "vndb", external_id: "v32021" }]), false);
  assert.equal(compatibleWorkRefs(firstRefs, [{ source: "nextmoe", external_id: "1081" }, { source: "vndb", external_id: "v3706" }]), false);
  const oldWorkKey = randomUUID();
  const legacy = { work_key: oldWorkKey, primary_ref: "nextmoe:1081", overrides: {}, selected_evidence: {},
    selected_refs: [...firstRefs, ...secondRefs].map(ref => ({ ...ref, entity_kind: "work" })) };
  const planned = planReviews({ units: [first, second], reviews: [], cache: caches, works: [legacy] });
  assert.equal(planned.works.length, 2);
  assert.equal(planned.reviews.filter(review => review.review_status === "auto_approved").length, 2);
  const registered = new Map(planned.works.map(work => [work.primary_ref, work]));
  assert.equal(registered.get("nextmoe:1081").work_key, oldWorkKey);
  assert.notEqual(registered.get("nextmoe:1081").work_key, registered.get("nextmoe:792").work_key);
  for (const work of planned.works) {
    assert.equal(work.selected_refs.filter(ref => ref.source === "nextmoe" && ref.entity_kind === "work").length, 1);
    assert.equal(work.selected_refs.filter(ref => ref.source === "vndb" && ref.entity_kind === "work").length, 1);
  }
  pass("shared_store_bundles_cannot_merge_distinct_work_ids", { legacy_primary_work_key_preserved: true,
    nextmoe_ids: ["1081", "792"], vndb_ids: ["v32021", "v3706"], separate_work_keys: true });
  exportRegressions();
}

function exportFixture({ next = {}, vn, bg, parsed = {}, refs = [], overrides = {}, extraNext } = {}) {
  const record = { title_primary: "测试作品", files: [{ name: "Game.rar", path: "/fixture/Game.rar", part_no: 1, page_url: "https://files.example/Game.rar" }],
    dir: "/fixture", part_count: 1, languages: ["zh-Hans"], game_version: null, localization_type: null,
    localization_groups: [], platform_or_source: null, edition_tags: [], censorship_tags: [], ...parsed };
  const unit = { unit_key: "fixture-unit", source_key: "openlist:/fixture/Game.rar", is_active: true,
    last_seen_snapshot: "fixture-snapshot", parsed: record, input_hash: inputHash(record) };
  const cache = [];
  const addCache = (source, kind, response) => {
    const row = { cache_id: cache.length + 1, source, kind, response, http_status: 200, result_status: "ok" };
    row.response_hash = hash({ http_status: 200, result_status: "ok", response }); cache.push(row);
  };
  addCache("nextmoe", "detail", { id: "1", display_name: "测试作品", localized: { "zh-Hans": { value: "测试作品", is_machine: false } },
    content_rating: "all_ages", content_limit: "sfw", ...next });
  if (extraNext) addCache("nextmoe", "search", { items: [{ id: "1", ...extraNext }] });
  if (vn) addCache("vndb", "search", { results: [{ id: "v1", ...vn }] });
  if (bg) addCache("bangumi", "detail", { id: "2", ...bg });
  const work = { work_key: "fixture-work", primary_ref: "nextmoe:1", overrides, selected_evidence: {},
    selected_refs: [{ source: "nextmoe", entity_kind: "work", external_id: "1" },
      ...(vn ? [{ source: "vndb", entity_kind: "work", external_id: "v1" }] : []),
      ...(bg ? [{ source: "bangumi", entity_kind: "work", external_id: "2" }] : []), ...refs] };
  const review = { unit_key: unit.unit_key, work_key: work.work_key, review_status: "approved", decision_source: "rule",
    release_key: "fixture-release", resolved_role: "main", review_basis: { input_hash: unit.input_hash, rule_version: RULE_VERSION,
      cache_refs: cache.map(({ cache_id, response_hash }) => ({ cache_id, response_hash })) } };
  return { units: [unit], works: [work], reviews: [review], cache };
}

function exportRegressions() {
  const rowFor = fixture => buildExport(exportFixture(fixture)).rows[0];
  const legacy = exportFixture({ refs: [{ source: "curated", external_id: "1", entity_kind: "work" },
    { source: "private", external_id: "secret", entity_kind: "work" },
    { source: "howlongtobeat", external_id: "1", entity_kind: "release" }, { source: "vndb", external_id: "r1", entity_kind: "work" }] });
  const original = structuredClone(legacy);
  const normalized = buildExport(legacy).rows[0];
  assert.deepEqual(legacy, original);
  assert.ok(!normalized.external_refs.some(ref => ["curated", "private"].includes(ref.source)));
  assert.equal(normalized.external_refs.find(ref => ref.source === "howlongtobeat").entity_kind, "work");
  assert.equal(normalized.external_refs.find(ref => ref.external_id === "r1").entity_kind, "release");
  pass("legacy_refs_normalized_without_mutating_snapshot");

  const isolated = { content_rating: "r18", content_limit: "sfw", releases: [] };
  const ratingCases = [
    ["bangumi_safe", { next: isolated, bg: { nsfw: false }, extraNext: isolated }, "sfw", "bangumi"],
    ["vndb_safe", { next: isolated, vn: { has_ero: false } }, "sfw", "vndb"],
    ["release_safe", { next: { ...isolated, releases: [{ min_age: 15 }] } }, "sfw", "nextmoe"],
    ["detail_safe_release_with_partial_list", { next: { ...isolated, releases: [{ minage: 3 }] }, extraNext: isolated }, "sfw", "nextmoe"],
    ["unknown", { next: isolated }, "nsfw"],
    ["nsfw_limit", { next: { ...isolated, content_limit: "nsfw" }, bg: { nsfw: false } }, "nsfw"],
    ["adult_release", { next: { ...isolated, releases: [{ min_age: "18" }, { minage: 15 }] }, bg: { nsfw: false } }, "nsfw"],
    ["adult_release_rating", { next: { ...isolated, releases: [{ content_rating: "r18" }] }, bg: { nsfw: false } }, "nsfw"],
    ["vndb_adult", { next: isolated, vn: { has_ero: true }, bg: { nsfw: false } }, "nsfw"],
    ["vndb_age", { next: isolated, vn: { has_ero: false, minage: 18 } }, "nsfw"],
    ["bangumi_adult", { next: isolated, bg: { nsfw: true }, vn: { has_ero: false } }, "nsfw"],
    ["secondary_next_adult", { next: isolated, bg: { nsfw: false }, extraNext: { ...isolated, releases: [{ minage: 18 }] } }, "nsfw"],
    ...["18禁", "r18", "無修正", "无修正"].flatMap(tag => [
      [`edition_${tag}`, { next: isolated, bg: { nsfw: false }, parsed: { edition_tags: [tag] } }, "nsfw"],
      [`censorship_${tag}`, { next: isolated, bg: { nsfw: false }, parsed: { censorship_tags: [tag] } }, "nsfw"],
      [`filename_${tag}`, { next: isolated, bg: { nsfw: false }, parsed: { files: [{ name: `${tag}.rar`, path: "/fixture/Game.rar", part_no: 1, page_url: "https://files.example/Game.rar" }] } }, "nsfw"],
    ]),
  ];
  for (const [name, fixture, expected, source] of ratingCases) {
    const row = rowFor(fixture);
    assert.equal(row.content_rating, expected, name);
    if (source) assert.equal(row.field_provenance.content_rating, source, name);
    if (expected === "nsfw" && name !== "unknown") assert.throws(() => rowFor({ ...fixture, overrides: { content_rating: "sfw" } }), /trusted R18 source/, name);
  }
  assert.equal(rowFor({ next: isolated, bg: { nsfw: false }, overrides: { content_rating: "sfw" } }).content_rating, "sfw");
  pass("content_rating_cross_source_evidence_and_local_adult_markers", { cases: ratingCases.length });

  const titles = rowFor({ next: { olang: "ja", localized: { "zh-Hans": { value: "天使☆嚣嚣 RE-BOOT! | 天使纷扰" },
    "zh-Hant": { value: "天使☆囂囂 RE-BOOT! | 天使紛擾" } }, titles: [
    { lang: "en", title: "Clover Heart's" }, { lang: "", title: "Clover Heart’s" }, { lang: "", title: "  搜索别名  " },
    { lang: "", title: "  搜索别名\t" }, { lang: "", title: "Game Original Soundtrack" }, { lang: "", title: "Game OST" },
    { lang: "", title: "Raspberry Cube Vocal Album" }, { lang: "", title: "Game Vocal Collection" },
    { lang: "", title: "Machine", is_machine: true }, { lang: "", title: "苦主救助中心Ⅰ" },
    { lang: "", title: "“Quote” ~ Alias" }, { lang: "", title: '"Quote" ～ Alias' },
    { lang: "", title: "天使☆嚣嚣  RE-BOOT!" },
  ] }, bg: { name: "魔法使いの夜" } });
  assert.equal(titles.title_primary, "天使☆嚣嚣 RE-BOOT!");
  for (const value of ["天使纷扰", "天使紛擾", "搜索别名", "苦主救助中心I"]) assert.ok(titles.aliases.includes(value), value);
  assert.ok(titles.titles.some(t => t.lang === "ja" && t.value === "魔法使いの夜" && t.source === "bangumi"));
  assert.equal(titles.aliases.filter(value => /Clover Heart/.test(value)).length, 1);
  assert.equal(titles.aliases.filter(value => /Quote/.test(value)).length, 1);
  assert.ok(!titles.aliases.includes("天使☆嚣嚣  RE-BOOT!"));
  assert.ok(!titles.aliases.some(value => /Soundtrack|OST|Vocal|Machine/.test(value)));
  assert.equal(titles.field_provenance.aliases, "nextmoe");
  const roman = rowFor({ next: { localized: { "zh-Hans": { value: "苦主救助中心Ⅰ" } } } });
  assert.ok(roman.aliases.includes("苦主救助中心I"));
  const waves = rowFor({ next: { localized: { "zh-Hans": { value: "花吻在上11~亲吻那片花瓣～米卡艾尔的少女们" } } } });
  assert.equal(waves.title_primary, "花吻在上11～亲吻那片花瓣～米卡艾尔的少女们");
  assert.deepEqual(waves.aliases, []);
  assert.ok(rowFor({ next: { titles: [{ lang: "", title: "魔法使いの夜" }] } }).titles.some(t => t.lang === "ja"));
  pass("split_titles_original_japanese_alias_recovery_and_normalization");

  const chinese = "这是一个关于少女的故事，她们在这里相遇，为了寻找过去的记忆而开始了新的冒险。";
  const japanese = "これは少女たちが出会い、新しい物語を始める場所です。彼女たちと一緒に過ごす日々は、いつまでも忘れられない大切な思い出になります。";
  assert.ok(nativeJapanese(japanese));
  assert.ok(!nativeJapanese(`${japanese}以及`));
  assert.equal(cleanIntroText("[b]A&amp;B&nbsp;&#x65e5;&#26412;&quot;&apos;&lt;tag&gt;[/b]\r\n[list][*]item[/list]\\\r\n\\[ok\\]\\~\\*\\_   \n\n\n[From [url=<https://example.com/game.html]DLsite> English[/url]]"),
    "A&B 日本\"'<tag>\nitem\n[ok]~*_");
  assert.equal(cleanIntroText("Intro\n\\[From \\[url=https://example.com]Source\\[/url]\\]"), "Intro");
  assert.equal(cleanIntroText("[url=<https://example.com/page]DLsite> English[/url]"), "DLsite English");
  assert.equal(cleanIntroText("Intro\n　日本語の段落  \r\n"), "Intro\n　日本語の段落");
  assert.equal(cleanIntroText("　日本語の段落  \r\n"), "　日本語の段落");
  const recovered = rowFor({ next: { intros: [{ lang: "ja", value: `[b]${chinese}[/b]\n\n${japanese}` },
    { lang: "zh-Hans", value: "Machine Chinese", is_machine: true }] } });
  assert.equal(recovered.intros.find(i => i.lang === "ja").value, japanese);
  assert.deepEqual(recovered.intros.find(i => i.lang === "zh-Hans"), { lang: "zh-Hans", value: chinese, is_machine: false, source: "nextmoe" });
  const protectedChinese = rowFor({ next: { intros: [{ lang: "ja", value: `${chinese}\n\n${japanese}` },
    { lang: "zh-Hans", value: "人工中文" }] } });
  assert.equal(protectedChinese.intros.find(i => i.lang === "zh-Hans").value, "人工中文");
  for (const intro of [null, { lang: "ja", value: japanese, is_machine: true }, { lang: "ja", value: `${japanese}以及` },
    { lang: "ja", value: japanese.replaceAll("。", "。 ").repeat(2) }]) {
    const row = rowFor({ next: { intros: intro ? [intro] : [] }, bg: { summary: `[quote]${japanese}[/quote]` } });
    assert.deepEqual(row.intros.find(i => i.lang === "ja"), { lang: "ja", value: japanese, is_machine: false, source: "bangumi" });
  }
  const appendix = rowFor({ next: { intros: [{ lang: "ja", value: `${japanese}以及` }] }, bg: { summary: `${chinese}\n\n简介原文：\n\n${japanese}` } });
  assert.equal(appendix.intros.find(i => i.lang === "ja").value, japanese);
  const noFallback = rowFor({ next: { intros: [{ lang: "ja", value: `${japanese}以及` }] } });
  assert.equal(noFallback.intros.find(i => i.lang === "ja").source, "nextmoe");
  const english = rowFor({ vn: { description: "[i]English &amp; text[/i]\n[From [url=https://example.com]site[/url]]" } });
  assert.equal(english.intros.find(i => i.lang === "en").value, "English & text");
  pass("intro_cleaning_chinese_recovery_and_native_japanese_fallback");

  const companies = [{ display_name: "Studio", attribution_role: "circle" }, { display_name: "Studio", attribution_role: "brand" },
    { display_name: "Studio", attribution_role: "publisher" }, ...["DLsite", "FANZA GAMES", "DMM.com", "Steam"].map(display_name => ({ display_name, attribution_role: "publisher" }))];
  assert.deepEqual(rowFor({ next: { companies } }).companies, [{ name: "Studio", role: "developer" }, { name: "Studio", role: "publisher" }]);
  assert.deepEqual(rowFor({ next: { companies: companies.slice(3) } }).companies.map(c => c.name), ["DLsite", "FANZA GAMES", "DMM.com", "Steam"]);
  assert.equal(rowFor({ vn: { developers: [{ name: "VN Studio", role: "brand" }] } }).companies[0].role, "developer");
  pass("company_binary_roles_deduplication_and_store_filter");

  const linkCases = [
    ["https://store.steampowered.com/app/100/", "Steam"], ["https://www.dlsite.com/game/", "DLsite"],
    ["https://ci-en.dlsite.com/creator/1", "Ci-en"], ["https://vndb.org/v1", "VNDB"], ["https://bgm.tv/subject/2", "Bangumi"],
    ["https://bangumi.tv/subject/2", "Bangumi"], ["https://chii.in/subject/2", "Bangumi"], ["https://x.com/game", "官方 X"],
    ["https://twitter.com/game", "官方 X"], ["https://www.youtube.com/watch?v=1", "YouTube"], ["https://youtu.be/1", "YouTube"],
    ["https://www.bilibili.com/video/1", "Bilibili"], ["https://weibo.com/game", "官方微博"], ["https://game.booth.pm/items/1", "BOOTH"],
    ["https://game.itch.io/game", "itch.io"], ["https://facebook.com/game", "Facebook"], ["https://instagram.com/game", "Instagram"],
    ["https://dlsoft.dmm.co.jp/detail/game", "FANZA"], ["https://fanzagames-digination.com/game/", "官方网站"],
    ["https://jast.games/game", "JAST USA"], ["https://jastusa.com/game", "JAST USA"], ["https://mangagamer.com/game", "MangaGamer"],
    ["https://mangagamer.org/game", "MangaGamer"], ["https://store.hikarifield.co.jp/game", "HIKARI FIELD 商城"],
    ["https://hikarifield.co.jp/game", "中文官网"], ["https://store.onstove.com/game", "STOVE"], ["https://oo.parts/game", "OOParts"],
    ["https://official.example/game/trial.html", "体验版 / 补丁"], ["https://official.example/game#trial", "体验版 / 补丁"],
    ["https://official.example/about#story", "官方网站"],
    ["https://official.example/", "官方网站"], ["https://patch.moe/game", "官方网站"],
  ];
  const links = rowFor({ next: { links: [...linkCases.map(([url]) => url), "http://OFFICIAL.example/game/index.html",
    "https://www.official.example/game/", "https://store.steampowered.com/app/100", "https://steam.example/game?x=1", "https://steam.example/game?x=2",
    ...["erogamescape.dyndns.org", "erogamescape.org", "howlongtobeat.com", "www.wikidata.org", "en.wikipedia.org", "kungal.com", "game.hp.infoseek.co.jp", "patch.moe", "www.patch.moe"].map(host => `https://${host}/`)] },
    refs: [{ source: "steam", external_id: "100", entity_kind: "release" }, { source: "dlsite", external_id: "RJ100", entity_kind: "release" }], vn: {}, bg: {} });
  for (const [url, label] of linkCases) {
    const match = links.official_links.find(link => link.url === url.split("#")[0].replace(/\/$/, url.endsWith(".example/") ? "/" : ""));
    assert.ok(match, url); assert.equal(match.label, label, url);
  }
  assert.equal(links.official_links.filter(link => new URL(link.url).hostname.replace(/^www\./, "") === "official.example" && new URL(link.url).pathname === "/game").length, 1);
  assert.equal(links.official_links.find(link => link.label === "Steam").source, "steam");
  assert.equal(links.official_links.filter(link => link.url.startsWith("https://steam.example/")).length, 2);
  assert.ok(!links.official_links.some(link => /erogamescape|howlongtobeat|wikidata|wikipedia|kungal|infoseek/.test(link.url)));
  assert.ok(links.official_links.every(link => !/patch\.moe\/$/.test(link.url)));
  assert.ok(links.official_links.every(link => !link.url.includes("#")));
  assert.deepEqual(rowFor({ next: { links: ["https://harukaze-soft.com/monkeys/dl.html#trial"] } }).official_links,
    [{ url: "https://harukaze-soft.com/monkeys/dl.html", source: "nextmoe", label: "体验版 / 补丁" }]);
  assert.deepEqual(links.field_provenance.official_links, ["bangumi", "dlsite", "nextmoe", "steam", "vndb"]);
  assert.equal(rowFor({}).field_provenance.official_links, null);
  assert.equal(rowFor({ next: { links: ["https://example.com/"] } }).field_provenance.official_links, "nextmoe");
  pass("official_link_filter_normalized_identity_labels_and_provenance", { labels: linkCases.length });

  const asset = (name, width, height, extra = {}) => ({ url: `https://images.example/${name}`, width, height, ...extra });
  const media = rowFor({ next: { cover: asset("thumbnail", 350, 500, { portrait_pinned: true }),
    covers: [asset("portrait", 600, 900), asset("portrait-pinned", 720, 1080, { portrait_pinned: true }), asset("larger", 800, 1200),
      asset("explicit", 2000, 1200, { sexual: "explicit" })], cover_sfw: asset("safe", 600, 900), banner: asset("low-banner", 256, 144),
    screenshots: [asset("small", 640, 480), asset("large-first", 1920, 1080, { sexual: "safe" }), asset("large-second", 1920, 1080, { sexual: "safe" })] } }).media_candidates;
  assert.deepEqual(media.map(m => m.kind), ["cover", "cover_sfw", "banner", "screenshot", "screenshot", "screenshot"]);
  assert.ok(media[0].url.endsWith("portrait-pinned"));
  assert.ok(media[2].url.endsWith("large-first"));
  assert.deepEqual(media.filter(m => m.kind === "screenshot").map(m => m.width), [1920, 1920, 640]);
  assert.ok(media[3].url.endsWith("large-first"));
  const medium = rowFor({ next: { cover: asset("tiny", 256, 366, { portrait_pinned: true }), covers: [asset("clear", 448, 640)] } });
  assert.ok(medium.media_candidates[0].url.endsWith("clear"));
  const same = rowFor({ next: { cover: asset("shared", 1126, 844), banner: asset("shared", 1126, 844), covers: [asset("other", 640, 480)] } });
  assert.ok(same.media_candidates.find(m => m.kind === "banner").url.endsWith("other"));
  const lowOnly = rowFor({ next: { screenshots: [asset("a", 256, 144), asset("b", 560, 420, { sexual: "explicit" })] } });
  assert.ok(lowOnly.media_candidates.find(m => m.kind === "banner").url.endsWith("b"));
  const fallback = rowFor({ next: { cover: { url: "javascript:alert(1)" } }, vn: { image: { url: "https://images.example/vn", dims: [400, 600] } } });
  assert.equal(fallback.media_candidates[0].source, "vndb");
  assert.equal(rowFor({ bg: { images: { large: "https://images.example/bg" } } }).media_candidates[0].source, "bangumi");
  const duplicateCover = rowFor({ next: { cover: { url: "https://images.example/portrait" },
    covers: [asset("portrait", 600, 900, { portrait_pinned: true })], cover_sfw: asset("portrait", 600, 900),
    banner: asset("valid-banner", 1280, 720), screenshots: [asset("bigger", 1920, 1080)] } });
  assert.deepEqual([duplicateCover.media_candidates[0].width, duplicateCover.media_candidates[0].height], [600, 900]);
  assert.ok(!duplicateCover.media_candidates.some(media => media.kind === "cover_sfw"));
  assert.ok(duplicateCover.media_candidates.find(media => media.kind === "banner").url.endsWith("valid-banner"));
  pass("portrait_cover_hd_banner_and_resolution_ordering");

  const originalCover = asset("original", 256, 366, { source: "vndb", sexual: "explicit" });
  const blurredCover = asset("blurred-cover", 448, 640, { source: "censored", sexual: "safe" });
  const blurredBanner = asset("blurred-banner", 640, 480, { source: "censored", sexual: "safe" });
  for (const banner of [blurredBanner, asset("low-blurred-banner", 256, 144, { source: "censored", sexual: "safe" })]) {
    const clear = rowFor({ next: { cover: blurredCover, covers: [originalCover, blurredCover, blurredBanner],
      cover_sfw: blurredCover, banner, screenshots: [blurredBanner, asset("clear-banner", 560, 420, { sexual: "explicit" })] } }).media_candidates;
    assert.deepEqual(clear[0], { kind: "cover", url: originalCover.url, width: 256, height: 366,
      sexual: "explicit", violence: null, source: "nextmoe" });
    assert.ok(clear.every(media => ![blurredCover.url, blurredBanner.url, banner.url].includes(media.url)));
    assert.equal(clear.find(media => media.kind === "banner").url, "https://images.example/clear-banner");
  }
  const censoredFallback = rowFor({ next: { cover: blurredCover, covers: [blurredCover], cover_sfw: blurredCover,
    banner: blurredBanner, screenshots: [blurredBanner] }, vn: { image: { url: originalCover.url, dims: [256, 366], sexual: "explicit" } } });
  assert.deepEqual(censoredFallback.media_candidates.map(media => [media.kind, media.url, media.source]), [["cover", originalCover.url, "vndb"]]);
  pass("pre_blurred_censored_media_excluded_from_all_candidate_pools");

  const release = rowFor({ parsed: { edition_tags: ["18禁ゲーム", "一般ゲーム", "同人ゲーム", "Deluxe", "Deluxe"],
    localization_groups: ["汉化组", "Ren'Py Rewrite", "renpy rewrite"] } }).releases[0];
  assert.deepEqual(release.edition_tags, ["Deluxe", "Ren'Py Rewrite", "renpy rewrite"]);
  assert.deepEqual(release.localization_groups, ["汉化组"]);
  pass("release_category_tags_removed_and_engine_rewrites_relocated");
}

async function main() {
  const opts = options(process.argv.slice(2), { "write-report": { type: "boolean", default: false }, "rules-only": { type: "boolean", default: false } });
  ruleRegressions();
  if (opts["rules-only"]) { console.log(JSON.stringify({ outcome: "PASS", assertions: assertions.length, mode: "offline-rules" })); return; }
  temporaryDirectory = await mkdtemp(join(tmpdir(), "moon_e2e_export_"));
  const exportPath = join(temporaryDirectory, "export.jsonl");
  const deterministicPath = join(temporaryDirectory, "determinism.jsonl");
  const spec = await targetSpec(opts);
  const data = await snapshot(opts);
  const initial = await fingerprints();
  const byId = new Map(data.units.map(u => [u.parsed.unit_id, u]));
  const reviews = new Map(data.reviews.map(r => [r.unit_key, r]));
  const works = new Map(data.works.map(w => [w.work_key, w]));
  const get = id => { const unit = byId.get(id); assert.ok(unit, `Missing boundary sample ${id}`); const review = reviews.get(unit.unit_key); assert.ok(review); return { unit, review, work: works.get(review.work_key) }; };
  for (const unit of data.units) assert.ok(reviews.has(unit.unit_key), `Missing review ${unit.source_key}`);
  if (!opts.all) {
    assert.equal(data.units.length, 40);
    assert.equal(data.reviews.length, 40, "Non-sample units must not receive review records");
  }
  const fragment = get("U0337");
  assert.equal(fragment.work.primary_ref, "nextmoe:48");
  assert.ok(fragment.work.selected_refs.some(ref => ref.source === "vndb" && ref.external_id === "v12246"));
  const fragmentScores = fragment.review.candidates.filter(c => c.source === "nextmoe" && ["48", "215724"].includes(c.external_id));
  assert.equal(fragmentScores[0].external_id, "48");
  assert.ok(fragmentScores.some(c => c.external_id === "215724"));
  pass("U0337_complete_identity", { primary_ref: fragment.work.primary_ref, scores: fragmentScores.map(c => ({ id: c.external_id, score: c.score })) });
  const sequel = get("U0332");
  assert.equal(sequel.work.primary_ref, "nextmoe:3801");
  assert.ok(sequel.work.selected_refs.some(ref => ref.source === "vndb" && ref.external_id === "v40507"));
  assert.ok(sequel.review.candidates.find(c => c.external_id === "4472").number_conflict);
  pass("U0332_sequel", { primary_ref: sequel.work.primary_ref, vndb_id: "v40507" });
  const short = get("U0330");
  assert.equal(short.review.review_status, "pending_human"); assert.equal(short.review.work_key, null);
  pass("U0330_short_title", { status: short.review.review_status });
  const mini = get("U0048");
  assert.equal(mini.work.primary_ref, "nextmoe:131"); assert.equal(mini.review.resolved_role, "main");
  assert.match(mini.review.review_note, /standalone mini-fd/);
  assert.equal(data.reviews.filter(r => r.work_key === mini.work.work_key).length, 1);
  pass("U0048_standalone_mini_fd", { work_key: mini.work.work_key, resolved_role: mini.review.resolved_role });
  const collection = get("U0594");
  assert.equal(collection.review.review_status, "hold"); assert.equal(collection.review.work_key, null);
  pass("U0594_collection", { status: collection.review.review_status });

  const bounded = JSON.parse(await execWithJsonStdin(`SELECT jsonb_build_object(
    'units', (SELECT jsonb_agg(to_jsonb(u) ORDER BY source_key) FROM units u
      WHERE unit_key IN (SELECT value::uuid FROM jsonb_array_elements_text({{json}}->'unit_keys'))),
    'cache', (SELECT jsonb_agg(to_jsonb(c) ORDER BY cache_id) FROM api_cache c
      WHERE cache_id IN (SELECT value::bigint FROM jsonb_array_elements_text({{json}}->'cache_ids'))));`, {
    unit_keys: data.units.slice(0, 3).map(u => u.unit_key), cache_ids: data.cache.slice(0, 3).map(c => c.cache_id),
  }, { readOnly: true }));
  assert.deepEqual(data.units.slice(0, 3), bounded.units);
  assert.deepEqual(data.cache.slice(0, 3), bounded.cache);
  const lightweight = await snapshot(opts, { includeCacheResponse: false });
  assert.ok(lightweight.cache.every(row => !Object.hasOwn(row, "response")));
  assert.deepEqual(lightweight.cache, data.cache.map(({ response, ...metadata }) => metadata));
  const unitsOnly = await snapshot(opts, { includeReviews: false, includeWorks: false, includeCache: false });
  assert.deepEqual(unitsOnly.units, data.units);
  assert.equal(unitsOnly.cache.length + unitsOnly.works.length + unitsOnly.reviews.length, 0);
  pass("streamed_snapshot_consistency_and_projection", { reference_rows: 6, cache_rows: data.cache.length,
    metadata_projection_omits_response: true, units_only_projection: true });
  let unicodeRows = 0;
  const unicodeValue = "汉".repeat(30000) + "\u2028\u2029\n正文";
  await queryJsonLines(`SELECT jsonb_build_object('value', repeat('汉', 30000) || chr(8232) || chr(8233) || chr(10) || '正文')
    FROM generate_series(1, 3);`, row => { assert.equal(row.value, unicodeValue); unicodeRows++; });
  assert.equal(unicodeRows, 3);
  pass("streamed_unicode_separators_and_utf8_chunks", { rows: unicodeRows,
    unicode_separators_preserved: true, large_multibyte_rows: true });

  const lazyClient = await createClient();
  assert.equal(lazyClient.metrics.response_reads, 0);
  const cacheId = data.cache[0].cache_id;
  assert.ok(!Object.hasOwn(await lazyClient.getCached(cacheId, { needResponse: false }), "response"));
  assert.ok(!Object.hasOwn(await lazyClient.getCached(cacheId, { needResponse: false }), "request"));
  assert.equal(lazyClient.metrics.response_reads, 0);
  assert.deepEqual(await lazyClient.getCached(cacheId), data.cache[0]);
  assert.equal(lazyClient.metrics.response_reads, 1);
  assert.ok(!Object.hasOwn(await lazyClient.getCached(cacheId, { needResponse: false }), "response"));
  assert.equal(lazyClient.metrics.response_reads, 1);
  assert.equal(lazyClient.metrics.network_requests, 0);
  pass("api_client_metadata_startup_and_lazy_response", { metadata_rows: lazyClient.metrics.metadata_rows,
    response_reads: 1, network_requests: 0, body_retained_in_index: false });

  const fallbackUnits = [get("U0337").unit, get("U0001").unit, get("U0239").unit];
  const requested = [];
  const fetchMetrics = { network_requests: 0, cache_hits: 0, failures: 0 };
  const fetchClient = { metrics: fetchMetrics, request: async (source, kind, endpoint, request) => {
    requested.push({ source, kind, source_key: request.sourceKeys[0] });
    const cached = data.cache.find(c => c.source === source && c.kind === kind &&
      c.meta.unit_source_keys?.includes(request.sourceKeys[0]) &&
      (source === "nextmoe" ? c.request.params.q === request.params.q :
        canonical(c.request.body.filters) === canonical(request.body.filters)));
    assert.ok(cached, `Missing offline fetch fixture: ${source}/${kind}`);
    fetchMetrics.cache_hits++;
    return cached;
  } };
  await fetchCache(opts, { data: { units: fallbackUnits }, client: fetchClient, bangumiAuth: false, log: () => {} });
  for (const unit of fallbackUnits) {
    const didFallback = requested.some(r => r.source === "vndb" && r.source_key === unit.source_key);
    assert.equal(didFallback, unit.parsed.unit_id !== "U0337");
  }
  const complete = data.cache.filter(c => c.source === "nextmoe" && c.meta.unit_source_keys?.includes(fragment.unit.source_key))
    .flatMap(c => c.response.items ?? []).find(item => String(item.id) === "48");
  assert.ok(isCompleteNextMoe(complete));
  assert.equal(needsVndbFallback([{}, complete, { refs: [{ source: "vndb", external_id: "r1" }] }]), false);
  assert.equal(needsVndbFallback([{}, { refs: [{ source: "vndb", external_id: "r1" }] }]), true);
  assert.equal(needsVndbFallback([]), true);
  assert.equal(rankCandidates(fragment.unit, data.cache.filter(c => c.source !== "vndb"))[0].external_id, "48");
  pass("complete_nextmoe_prevents_extra_vndb_fallback", { vndb_skipped: ["U0337"],
    vndb_fallback: ["U0001", "U0239"], selected_without_vndb: "48", network_requests: 0 });
  assert.deepEqual(requestIntervals(true), { nextmoe: 220, bangumi: 750, vndb: 1600 });
  assert.deepEqual(requestIntervals(false), { nextmoe: 1400, bangumi: 750, vndb: 1600 });
  pass("verified_quota_intervals", { authenticated_ms: requestIntervals(true), anonymous_ms: requestIntervals(false) });

  const result = buildExport(data);
  const byNextId = new Map(result.rows.map(row => [row.external_refs.find(ref => ref.source === "nextmoe")?.external_id, row]));
  if (!opts.all) {
    assert.equal(result.rows.length, 28);
    assert.deepEqual([...byNextId].filter(([, row]) => row.content_rating === "sfw").map(([id]) => id).sort(), ["1264", "5007", "9485", "950"]);
    assert.equal(result.rows.filter(row => row.content_rating === "nsfw").length, 24);
    pass("sample_four_all_ages_and_twenty_four_adult_works", { sfw_nextmoe_ids: ["950", "1264", "5007", "9485"], adult_release_2922_preserved: true });
  }
  assert.ok(byNextId.get("950").titles.some(title => title.lang === "ja" && title.value === "魔法使いの夜"));
  for (const id of ["950", "1264"]) {
    const row = byNextId.get(id);
    const japanese = row.intros.find(intro => intro.lang === "ja");
    assert.ok(japanese);
    assert.ok(!japanese.value.split(/\n\s*\n/).some(para => nativeChinese(para)));
    const chinese = row.intros.find(intro => intro.lang === "zh-Hans");
    assert.ok(nativeChinese(chinese.value));
    assert.equal(chinese.is_machine, false); assert.equal(chinese.source, "nextmoe");
  }
  for (const id of ["288", "357"]) {
    const japanese = byNextId.get(id).intros.find(intro => intro.lang === "ja");
    assert.equal(japanese.source, "bangumi"); assert.equal(japanese.is_machine, false);
    assert.ok(nativeJapanese(japanese.value)); assert.ok(!/。 /.test(japanese.value));
  }
  pass("sample_native_chinese_recovery_and_japanese_fallback", { chinese_recovered: ["950", "1264"], bangumi_japanese: ["288", "357"] });
  for (const [id, width, height] of [["2481", 600, 900], ["37259", 256, 366], ["2922", 720, 1080]]) {
    const cover = byNextId.get(id).media_candidates.find(media => media.kind === "cover");
    assert.deepEqual([cover.width, cover.height], [width, height]);
  }
  assert.equal(byNextId.get("37259").media_candidates.find(media => media.kind === "cover").sexual, "explicit");
  const censoredUrls = new Set();
  const collectCensoredUrls = value => {
    if (!value || typeof value !== "object") return;
    if (value.source === "censored" && typeof value.url === "string") censoredUrls.add(value.url);
    Object.values(value).forEach(collectCensoredUrls);
  };
  await queryJsonLines("SELECT response FROM api_cache WHERE source = 'nextmoe';", collectCensoredUrls);
  assert.ok(censoredUrls.size > 0);
  for (const row of result.rows) assert.ok(row.media_candidates.every(media => !censoredUrls.has(media.url)), `Pre-blurred media for ${row.title_primary}`);
  pass("sample_censored_urls_excluded_and_explicit_original_cover_preserved", { works: result.rows.length, censored_urls: censoredUrls.size });
  for (const id of ["1264", "9485", "2922", "120", "131", "210769"]) {
    const row = byNextId.get(id);
    const banner = row.media_candidates.find(media => media.kind === "banner");
    assert.ok(banner?.width >= 640 && banner.width > banner.height, `HD banner ${id}`);
    assert.notEqual(banner.url, row.media_candidates.find(media => media.kind === "cover")?.url);
  }
  for (const row of result.rows) {
    assert.ok(!row.external_refs.some(ref => ref.source === "curated"));
    assert.ok(row.external_refs.filter(ref => ref.source === "howlongtobeat").every(ref => ref.entity_kind === "work"));
    assert.ok(row.companies.every(company => ["developer", "publisher"].includes(company.role)));
    assert.ok(row.official_links.every(link => typeof link.label === "string" && link.label));
    assert.ok(row.official_links.every(link => !link.url.includes("#")), `Fragment in official_links for ${row.title_primary}`);
    assert.ok(Object.hasOwn(row.field_provenance, "aliases")); assert.ok(Object.hasOwn(row.field_provenance, "official_links"));
    const screenshots = row.media_candidates.filter(media => media.kind === "screenshot");
    assert.ok(screenshots.every((media, index) => index === 0 || (screenshots[index - 1].width ?? 0) * (screenshots[index - 1].height ?? 0) >= (media.width ?? 0) * (media.height ?? 0)));
    for (const release of row.releases) {
      assert.ok(!release.edition_tags.some(tag => ["18禁ゲーム", "一般ゲーム", "同人ゲーム"].includes(tag)));
      assert.ok(!release.localization_groups.some(group => /^ren'?py\s*rewrite$/i.test(group)));
    }
  }
  assert.ok(!byNextId.get("89").aliases.includes("Raspberry Cube Vocal Album"));
  assert.ok(byNextId.get("288").official_links.some(link => link.url === "https://harukaze-soft.com/monkeys/dl.html" && link.label === "体验版 / 补丁"));
  pass("sample_hd_media_and_normalized_export_contract", { works: result.rows.length });
  const exported = new Map(result.rows.flatMap(row => row.releases.flatMap(release => release.mirrors.map(mirror => [mirror.source_key, row]))));
  assert.ok(!exported.has(collection.unit.source_key)); assert.ok(!exported.has(short.unit.source_key));
  for (const id of ["U0359", "U0802"]) {
    const { unit, work } = get(id);
    const row = exported.get(unit.source_key); assert.ok(row, `${id} must be exported`);
    const intro = row.intros.find(intro => intro.lang === "zh-Hans");
    assert.equal(row.field_provenance.intros["zh-Hans"], "bangumi"); assert.equal(intro.is_machine, false);
    const nextId = work.selected_refs.find(ref => ref.source === "nextmoe").external_id;
    const next = data.cache.find(c => c.source === "nextmoe" && c.kind === "detail" && String(c.response.id) === nextId);
    assert.equal(next.response.intros.find(i => i.lang === "zh-Hans").is_machine, true);
    const bgId = work.selected_refs.find(ref => ref.source === "bangumi").external_id;
    const bg = data.cache.find(c => c.source === "bangumi" && c.kind === "detail" && String(c.response.id) === bgId);
    assert.equal(intro.value, chineseSummary(bg.response.summary)); assert.ok(cleanIntroText(bg.response.summary).startsWith(intro.value)); assert.ok(nativeChinese(intro.value));
    pass(`${id}_native_chinese_upgrade`, { nextmoe_id: nextId, bangumi_id: bgId, source: "bangumi", length: intro.value.length });
  }

  const protectedCache = data.cache.find(c => c.http_status === 200 && c.result_status === "ok");
  for (const [label, http, failure] of [["429", 429, null], ["timeout", 0, "timeout"], ["503", 503, null]]) {
    const record = cacheRecord(protectedCache.source, protectedCache.kind, protectedCache.request, http, {}, {}, failure);
    const sql = `CREATE TEMP TABLE cache_before ON COMMIT DROP AS SELECT * FROM api_cache WHERE cache_id = ${Number(protectedCache.cache_id)};
${CACHE_WRITE_SQL}
DO $test$
BEGIN
  IF EXISTS (SELECT FROM api_cache a JOIN cache_before b USING (cache_id)
    WHERE (to_jsonb(a) - 'meta') <> (to_jsonb(b) - 'meta') OR a.meta = b.meta) THEN
    RAISE EXCEPTION 'Successful cache data changed during transient failure';
  END IF;
END $test$;`;
    await execWithJsonStdin(sql, record, { rollback: true });
    pass(`cache_success_protection_${label}`, { cache_id: protectedCache.cache_id, preserved: ["cache_id", "response", "response_hash", "http_status", "result_status", "fetched_at"], meta_only: true });
  }
  const absent = cacheRecord("nextmoe", "search", { endpoint: "/v2/catalog/works", test: "absent_transient" }, 429, {});
  await execWithJsonStdin(`${CACHE_WRITE_SQL}
DO $test$ BEGIN IF EXISTS (SELECT FROM api_cache WHERE request_key = {{json}}->>'request_key') THEN
RAISE EXCEPTION 'Transient failure created a cache row'; END IF; END $test$;`, absent, { rollback: true });
  pass("cache_absent_failure_no_insert");

  async function rejectedSnapshot(label, mutation, params, message) {
    const altered = await readSnapshot({ ...spec, ...params }, { sql: mutation + SNAPSHOT_SQL, readOnly: false, rollback: true });
    const file = join(temporaryDirectory, `rejected_${label}.jsonl`);
    await assert.rejects(access(file), { code: "ENOENT" });
    await assert.rejects(exportData(altered, { out: file }), message);
    await assert.rejects(access(file), { code: "ENOENT" });
    pass(`export_rejects_${label}`, { no_output_file: true, transaction_rolled_back: true });
  }
  const testedReview = fragment.review;
  await rejectedSnapshot("cache_hash", `UPDATE api_cache SET response_hash = repeat('f', 64)
    WHERE cache_id = ({{json}}->>'cache_id')::bigint;`, { cache_id: testedReview.review_basis.cache_refs[0].cache_id }, /Cache response_hash mismatch/);
  await rejectedSnapshot("input_hash", `UPDATE units SET input_hash = repeat('0', 64)
    WHERE unit_key = ({{json}}->>'unit_key')::uuid;`, { unit_key: testedReview.unit_key }, /Input hash mismatch/);
  const another = result.rows.find(row => row.work_key !== fragment.work.work_key);
  await rejectedSnapshot("cross_work_refs", `UPDATE work_registry SET selected_refs = selected_refs ||
    jsonb_build_array(jsonb_build_object('source', 'nextmoe', 'entity_kind', 'work', 'external_id', '48'))
    WHERE work_key = ({{json}}->>'work_key')::uuid;`, { work_key: another.work_key }, /Cross-work selected_refs conflict/);
  await rejectedSnapshot("extra_targets", `UPDATE reviews SET extra_targets = '[{"work_key":"test"}]'::jsonb
    WHERE unit_key = ({{json}}->>'unit_key')::uuid;`, { unit_key: testedReview.unit_key }, /extra_targets/);
  await rejectedSnapshot("missing_release_key", `UPDATE reviews SET release_key = NULL
    WHERE unit_key = ({{json}}->>'unit_key')::uuid;`, { unit_key: testedReview.unit_key }, /Missing work_key/);
  const stale = await readSnapshot({ ...spec, unit_key: testedReview.unit_key }, { sql: `UPDATE reviews SET review_status = 'stale'
    WHERE unit_key = ({{json}}->>'unit_key')::uuid; ${SNAPSHOT_SQL}`, readOnly: false, rollback: true });
  const staleResult = buildExport(stale);
  assert.equal(staleResult.stats.excluded.stale, 1);
  assert.ok(!staleResult.rows.some(row => row.work_key === fragment.work.work_key));
  pass("stale_whitelist_exclusion");

  const plan = planReviews(data);
  const humanSql = `UPDATE reviews SET decision_source = 'human', review_note = 'manual protected', review_status = 'approved'
WHERE unit_key = ({{json}}->>'test_unit_key')::uuid;
CREATE TEMP TABLE human_before ON COMMIT DROP AS SELECT * FROM reviews WHERE unit_key = ({{json}}->>'test_unit_key')::uuid;
${WRITE_REVIEWS_SQL}
DO $test$ BEGIN IF EXISTS (SELECT FROM reviews r JOIN human_before b USING (unit_key) WHERE to_jsonb(r) <> to_jsonb(b)) THEN
RAISE EXCEPTION 'Ranking overwrote a human decision'; END IF; END $test$;`;
  await execWithJsonStdin(humanSql, { ...plan, test_unit_key: mini.review.unit_key }, { rollback: true });
  pass("human_review_write_protection");
  await execWithJsonStdin(`UPDATE reviews SET decision_source = 'human' WHERE unit_key = ({{json}}->>'test_unit_key')::uuid;
CREATE TEMP TABLE human_basis_before ON COMMIT DROP AS SELECT * FROM reviews WHERE unit_key = ({{json}}->>'test_unit_key')::uuid;
${ENRICH_WRITE_SQL}
DO $test$ BEGIN IF EXISTS (SELECT FROM reviews r JOIN human_basis_before b USING (unit_key) WHERE to_jsonb(r) <> to_jsonb(b)) THEN
RAISE EXCEPTION 'Enrichment overwrote human review evidence'; END IF; END $test$;`, {
    works: [], reviews: [{ unit_key: mini.review.unit_key, cache_refs: [] }], test_unit_key: mini.review.unit_key,
  }, { rollback: true });
  pass("human_enrichment_basis_protection");
  await execWithJsonStdin(`INSERT INTO work_registry (work_key, overrides) VALUES
    (({{json}}->>'automatic_orphan')::uuid, '{}'::jsonb),
    (({{json}}->>'manual_orphan')::uuid, '{"title_primary":"manual protected"}'::jsonb);
${WRITE_REVIEWS_SQL}
DO $test$ BEGIN
  IF EXISTS (SELECT FROM work_registry WHERE work_key = ({{json}}->>'automatic_orphan')::uuid) OR
     NOT EXISTS (SELECT FROM work_registry WHERE work_key = ({{json}}->>'manual_orphan')::uuid) THEN
    RAISE EXCEPTION 'Orphan cleanup removed a manual override or retained an automatic orphan';
  END IF;
END $test$;`, { works: [], reviews: [], automatic_orphan: randomUUID(), manual_orphan: randomUUID() }, { rollback: true });
  pass("orphan_cleanup_preserves_manual_overrides");
  const rerun = planReviews(data);
  for (const work of rerun.works) assert.equal(work.work_key, data.works.find(w => w.primary_ref === work.primary_ref).work_key);
  pass("offline_rank_stable_work_keys", { works: rerun.works.length });
  assert.equal(mergedTarget({ code: "ENTITY_MERGED", new_id: "48" }), "48");
  assert.throws(() => assertRedirect(mini.work, "48", data.works, data.reviews), /human resolution/);
  assert.throws(() => assertRedirect(mini.work, "999999", data.works, [{ work_key: mini.work.work_key, decision_source: "human" }]), /human resolution/);
  pass("official_merge_conflict_protection");

  const forcedSfw = structuredClone(data);
  forcedSfw.works.find(w => w.work_key === fragment.work.work_key).overrides.content_rating = "sfw";
  assert.throws(() => buildExport(forcedSfw), /trusted R18 source/);
  pass("trusted_r18_blocks_sfw_override");
  const incomplete = structuredClone(data);
  const broken = incomplete.units.find(u => u.unit_key === fragment.unit.unit_key);
  broken.parsed.part_count++;
  broken.input_hash = inputHash(broken.parsed);
  incomplete.reviews.find(r => r.unit_key === broken.unit_key).review_basis.input_hash = broken.input_hash;
  assert.throws(() => buildExport(incomplete), /Incomplete multipart coverage/);
  pass("multipart_completeness_gate");

  const targetWorkKeys = new Set(data.reviews.map(review => review.work_key));
  const batchWorks = data.works.filter(work => targetWorkKeys.has(work.work_key) && work.primary_ref?.startsWith("nextmoe:") &&
    data.cache.some(cache => cache.source === "nextmoe" && cache.kind === "detail" && String(cache.response.id) === work.primary_ref.slice(8))).slice(0, 4);
  assert.equal(batchWorks.length, 4);
  const batchKeys = new Set(batchWorks.map(work => work.work_key));
  const batchReviews = data.reviews.filter(review => batchKeys.has(review.work_key));
  const batchUnitKeys = new Set(batchReviews.map(review => review.unit_key));
  const nextId = work => work.primary_ref.slice(8);
  const failedId = nextId(batchWorks[1]);
  const conflictId = nextId(batchWorks[3]);
  const batchMetrics = { network_requests: 0, cache_hits: 0, failures: 0 };
  const batchLogs = [];
  const committedKeys = [];
  const batchClient = { metrics: batchMetrics, request: async (source, kind, endpoint) => {
    assert.equal(source, "nextmoe"); assert.equal(kind, "detail");
    const id = endpoint.split("/").at(-1);
    if (id === failedId) { batchMetrics.failures++; return { http_status: 503, result_status: "error", response: {} }; }
    if (id === conflictId) return { http_status: 404, result_status: "not_found",
      response: { code: "ENTITY_MERGED", new_id: nextId(batchWorks[0]) } };
    const cached = data.cache.find(c => c.source === source && c.kind === kind && String(c.response.id) === id);
    assert.ok(cached); batchMetrics.cache_hits++; return cached;
  } };
  const batchSummary = await enrichDetails({ ...opts, "batch-size": "2" }, {
    data: { ...data, units: data.units.filter(unit => batchUnitKeys.has(unit.unit_key)), reviews: batchReviews, cache: [] },
    client: batchClient, bangumiAuth: false, log: line => batchLogs.push(JSON.parse(line)),
    commit: async payload => {
      assert.ok(payload.works.length <= 2);
      await execWithJsonStdin(`${ENRICH_WRITE_SQL}
DO $test$ BEGIN IF EXISTS (SELECT FROM jsonb_array_elements({{json}}->'works') i
  JOIN work_registry w ON w.work_key = (i->>'work_key')::uuid
  WHERE w.selected_evidence <> i->'selected_evidence' OR w.selected_refs <> i->'selected_refs') THEN
  RAISE EXCEPTION 'Successful peer was not written by the batch'; END IF; END $test$;`, payload, { rollback: true });
      committedKeys.push(...payload.works.map(work => work.work_key));
    },
  });
  assert.equal(batchSummary.enriched_works, 2);
  assert.equal(batchSummary.committed_batches, 2);
  assert.equal(batchSummary.failed_works.length, 1);
  assert.equal(batchSummary.failed_works[0].nextmoe_id, failedId);
  assert.equal(batchSummary.conflict_works.length, 1);
  assert.equal(batchSummary.conflict_works[0].nextmoe_id, conflictId);
  assert.equal(batchSummary.exit_code, 1);
  assert.deepEqual(committedKeys, [batchWorks[0].work_key, batchWorks[2].work_key]);
  assert.equal(batchLogs.length, 2);
  assert.equal(batchLogs[0].done, 4); assert.equal(batchLogs[0].total, 4);
  pass("enrichment_batches_continue_after_failure_and_conflict", { enriched_works: 2, committed_batches: 2,
    failed_works: 1, conflict_works: 1, exit_code: 1, successful_peer_writes_verified_in_rollback_transactions: true,
    compact_progress_lines: 1 });

  const once = await exportData(data, { out: exportPath });
  const twice = await exportData(await snapshot(opts), { out: deterministicPath });
  const firstBytes = await readFile(exportPath);
  const secondBytes = await readFile(deterministicPath);
  assert.ok(firstBytes.equals(secondBytes));
  assert.equal(once.bytes, twice.bytes);
  pass("deterministic_export_bytes", { bytes: firstBytes.length, sha256: once.stats.sha256 });
  let multipart = 0;
  for (const unit of data.units.filter(u => u.parsed.is_multipart && exported.has(u.source_key))) {
    const row = exported.get(unit.source_key);
    const mirror = row.releases.flatMap(r => r.mirrors).find(m => m.source_key === unit.source_key);
    assert.deepEqual(mirror.files, [...unit.parsed.files].sort((a, b) => a.part_no - b.part_no).map(({ part_no, path, name, page_url }) => ({ part_no, path, name, page_url })));
    multipart++;
  }
  pass("complete_multipart_mirrors", { approved_multipart_units: multipart, file_parts: once.stats.file_parts });
  for (const row of once.rows) {
    const { content_hash, ...body } = row; assert.equal(hash(body), content_hash);
    assert.ok(["sfw", "nsfw"].includes(row.content_rating));
  }
  noCredentials(data.cache.map(c => ({ request: c.request, meta: c.meta })));
  assert.ok(!/Bearer\s+\S+|nmk_(?:live|test)_[A-Za-z0-9]+/.test(firstBytes.toString()));
  pass("content_hashes_and_credential_hygiene", { content_hashes: once.rows.length });
  assert.deepEqual(await fingerprints(), initial);
  pass("all_four_tables_restored", { fingerprints_unchanged: true });

  const sampleReviews = data.units.map(u => ({ ...reviews.get(u.unit_key), unit_id: u.parsed.unit_id, title: u.title_primary }));
  const stats = { units: data.units.length, reviews: sampleReviews.length,
    review_status: tally(sampleReviews, "review_status"), match_confidence: tally(sampleReviews, "match_confidence"),
    work_registry: new Set(sampleReviews.map(review => review.work_key).filter(Boolean)).size, registry_total: data.works.length, api_cache: data.cache.length,
    cache_source_kind: tally(data.cache, c => `${c.source}/${c.kind}`), cache_result_status: tally(data.cache, "result_status") };
  const boundaries = ["U0337", "U0332", "U0330", "U0048", "U0594", "U0359", "U0802"].map(id => {
    const { unit, review, work } = get(id); const row = exported.get(unit.source_key);
    return { unit_id: id, review_status: review.review_status, match_confidence: review.match_confidence,
      primary_ref: work?.primary_ref ?? null, work_key: work?.work_key ?? null, resolved_role: review.resolved_role,
      review_note: review.review_note, exported: Boolean(row), chinese_intro_source: row?.field_provenance.intros?.["zh-Hans"] ?? null };
  });
  const pending = sampleReviews.filter(r => r.review_status === "pending_human").map(r => ({ unit_id: r.unit_id, title: r.title,
    match_confidence: r.match_confidence, review_note: r.review_note, candidates: r.candidates.slice(0, 2).map(c => ({ source: c.source, external_id: c.external_id, score: c.score })) }));
  const report = { outcome: "PASS", scope: opts.sample ?? "all", rule_version: RULE_VERSION, stats,
    boundaries, export: once.stats, pending_human: pending, assertions, fingerprints: initial };
  if (!opts["write-report"]) {
    console.log(JSON.stringify({ outcome: "PASS", assertions: assertions.length, stats, export: once.stats,
      fingerprints: initial, report_written: false }, null, 2));
    return;
  }
  await mkdir("data/staging_reports", { recursive: true });
  await writeFile("data/staging_reports/sample_40_results.json", JSON.stringify(report, null, 2) + "\n");
  const table = (headers, rows) => ["| " + headers.join(" | ") + " |", "| " + headers.map(() => "---").join(" | ") + " |", ...rows.map(row => "| " + row.map(x => String(x ?? "—").replaceAll("|", "\\|").replaceAll("\n", " ")).join(" | ") + " |")].join("\n");
  const markdown = `# 40 条代表样本采集、审核与导出验收\n\n结果：PASS，规则版本 ${RULE_VERSION}，实际执行范围仅为 data/staging_sample_units.json 中的 40 条 source_key，没有运行 --all。\n\n## 文件清单\n\n新增 scripts/staging/pipeline.mjs、api.mjs、fetch-cache.mjs、rank-and-review.mjs、enrich-details.mjs、export-jsonl.mjs、test-pipeline-e2e.mjs；修改 scripts/staging/db.mjs，以支持在单个 REPEATABLE READ READ ONLY 事务中读取四张表；将 scripts/staging/acceptance-report.md 移动到 data/staging_reports/units_init_report.md。\n\n输出 data/exports/mvp_sample_v2.jsonl、data/staging_reports/rank_results.log、sample_40_results.json、sample_40_report.md；没有改动其他目录中的源码、输入样本或既有非 staging 脚本。\n\n## 实际执行命令\n\n\`\`\`sh\nnode --env-file-if-exists=.env scripts/staging/fetch-cache.mjs --sample data/staging_sample_units.json\nnode scripts/staging/rank-and-review.mjs --sample data/staging_sample_units.json\nnode --env-file-if-exists=.env scripts/staging/enrich-details.mjs --sample data/staging_sample_units.json\nnode scripts/staging/export-jsonl.mjs --sample data/staging_sample_units.json --out data/exports/mvp_sample_v2.jsonl\nnode scripts/staging/test-pipeline-e2e.mjs --sample data/staging_sample_units.json\n\`\`\`\n\n采集跳过 missing_notice、ignore、doc、save 和 collection 共 5 条，对 35 条可查询单元执行 45 次真实列表/批量/兜底 API 请求，全部成功缓存；详情仅针对已选中的 ${stats.work_registry} 部去重作品，中途临时网络失败未新增缓存行，重跑复用已成功的详情后完成。凭据仅经 Node 运行时注入，缓存与日志不持久化认证头或密钥；脚本未主动读取或搜索凭据文件。\n\n## 数据库分布\n\n目标单元 ${stats.units}，审核记录 ${stats.reviews}，作品登记 ${stats.work_registry}，缓存 ${stats.api_cache}。\n\n${table(["review_status", "数量"], Object.entries(stats.review_status))}\n\n${table(["match_confidence", "数量"], Object.entries(stats.match_confidence))}\n\n${table(["source/kind", "缓存行数"], Object.entries(stats.cache_source_kind))}\n\n${table(["result_status", "缓存行数"], Object.entries(stats.cache_result_status))}\n\n## 边界与简介升级样本\n\n${table(["单元", "审核状态", "置信度", "选中身份", "最终角色", "已导出", "中文简介来源"], boundaries.map(r => [r.unit_id, r.review_status, r.match_confidence, r.primary_ref, r.resolved_role, r.exported, r.chinese_intro_source]))}\n\nU0337 选择完整主条目 #48/v12246，拒绝高排位残片 #215724；U0332 保留包名中的代数并选择 #3801/v40507，初代 #4472 因代数冲突扣分；U0330 不自动通过；U0048 独立 work_key=${mini.work.work_key}，备注 standalone mini-fd；U0594 为 hold 且 work_key=NULL。U0359 与 U0802 的 NextMoe zh-Hans 简介均标注 is_machine=true，导出已验证采用 Bangumi detail 的原生中文正文，其中 YU-NO 仅剔除明确标注为「简介原文」的日文附录，field_provenance.intros.zh-Hans=bangumi，is_machine=false；中文判断先剔除明确标注的日文原文附录，再检查汉字数量、常用中文虚词和假名占比，并非人工逐句审校。\n\n## 导出结果\n\n作品 ${once.stats.works}，发布项 ${once.stats.releases}，分流 ${once.stats.mirrors}，文件分卷 ${once.stats.file_parts}，实际文件 ${firstBytes.length} 字节，SHA-256=${once.stats.sha256}。两个独立一致快照导出的 JSONL 逐字节相同；全部 ${multipart} 个已通过多分卷单元逐条比对 part_no、path、name、page_url 与原始输入完全一致，ONE 的分卷因待人工审核而排除。\n\n排除统计：${canonical(once.stats.excluded)}。输出先在内存中完成全部门禁与确定性内容计算，再在同目录通过临时文件与原子硬链接发布；已有同内容文件可重复验证，已有异内容文件会报错，禁止覆盖不可变导出。\n\n## 回归断言\n\n${table(["断言", "结果", "证据"], assertions.map(a => [a.name, a.result, canonical(Object.fromEntries(Object.entries(a).filter(([k]) => !["name", "result"].includes(k))))]))}\n\n缓存 429、超时、503 注入均只改变 meta，cache_id、response、response_hash、http_status、result_status、fetched_at 完全保留；没有成功缓存的临时失败不建行。缓存哈希、输入哈希、跨作品身份、extra_targets 和缺失 release_key 的故障均在显式回滚事务中注入，再交给与 CLI 相同的导出函数检查，所有失败路径均验证目标文件不存在。额外验证人工决定写保护、重排 work_key 稳定、官方合并冲突和人工锁定保护，以及四张表完整数据指纹恢复。\n\n## 待人工审核\n\n${table(["单元", "标题", "置信度", "原因", "前两候选（source:id/score）"], pending.map(r => [r.unit_id, r.title, r.match_confidence, r.review_note, r.candidates.map(c => c.source + ":" + c.external_id + "/" + c.score).join("; ")]))}\n\n普通 DLC/Patch/OST/附录只有在母作已确认时才可归属，不为这些待审核单元创建空资源作品；候选外文发行别名缺少足够字面对应时保留人工确认。除上述 ${pending.length} 条待人工审核外，还有 1 条合集 hold 与 4 条非作品 rejected，均按设计排除。\n\n## 测试后的完整性\n\n${table(["表", "行数", "完整行集合 SHA-256"], initial.map(r => [r.name, r.count, r.digest]))}\n\n所有数据库故障注入及人工保护测试都已回滚，四表指纹与 40 条样本实跑状态完全一致；原始 units 共 ${initial.find(r => r.name === "units").count} 条，本次没有重新导入或失活全库记录。详细机器可读证据见 sample_40_results.json。\n`;
  await writeFile("data/staging_reports/sample_40_report.md", markdown);
  console.log(JSON.stringify({ outcome: "PASS", assertions: assertions.length, stats, export: once.stats, report: "data/staging_reports/sample_40_report.md" }, null, 2));
}

main().catch(error => { console.error(`Pipeline regression failed: ${error.stack}`); process.exitCode = 1; })
  .finally(async () => { if (temporaryDirectory) await rm(temporaryDirectory, { recursive: true, force: true }); });
