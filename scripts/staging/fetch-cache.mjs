#!/usr/bin/env node
import { options, snapshot, NON_WORK_ROLES, queryTitles, vndbId, itemsOf, direct, progressReporter } from "./pipeline.mjs";
import { createClient, hasBangumiAuth } from "./api.mjs";

const VNDB_FIELDS = "id,title,alttitle,titles{lang,title,latin,official,main},olang,released,description,image{id,url,dims,sexual,violence},developers{id,name,original}";

export function isCompleteNextMoe(item) {
  return Boolean(item && Array.isArray(item.refs) &&
    item.refs.some(ref => ref.source === "vndb" && /^v\d+$/i.test(ref.external_id)) &&
    typeof item.release_date === "string" && item.release_date.trim() &&
    Array.isArray(item.companies) && item.companies.length);
}

export function needsVndbFallback(next) {
  return !next.some(isCompleteNextMoe);
}

export async function fetchCache(opts, { data: suppliedData, client: suppliedClient, log = console.log,
  bangumiAuth = hasBangumiAuth } = {}) {
  const data = suppliedData ?? await snapshot(opts, { includeReviews: false, includeWorks: false, includeCache: false });
  const targets = data.units.filter(u => u.is_active && !NON_WORK_ROLES.has(u.resource_role) && u.resource_role !== "collection");
  const client = suppliedClient ?? await createClient(opts);
  const progress = progressReporter("fetch", targets.length, client.metrics, { log });
  const ids = [...new Set(targets.map(u => vndbId(u.parsed)).filter(Boolean))].sort();
  const byRef = new Map();
  for (let i = 0; i < ids.length; i += 100) {
    const batch = ids.slice(i, i + 100);
    const cache = await client.request("nextmoe", "batch_refs", "/v2/catalog/works", {
      params: { refs: batch.map(id => `vndb:${id}`).join(","), nsfw: true, view: "full" },
      sourceKeys: targets.filter(u => batch.includes(vndbId(u.parsed))).map(u => u.source_key),
    });
    for (const item of itemsOf(cache)) for (const ref of item.refs ?? []) {
      if (ref.source === "vndb" && batch.includes(ref.external_id)) {
        const list = byRef.get(ref.external_id) ?? []; list.push(item); byRef.set(ref.external_id, list);
      }
    }
  }
  let done = 0;
  for (const unit of targets) {
    const sourceKeys = [unit.source_key];
    const queries = queryTitles(unit.parsed);
    let next = byRef.get(vndbId(unit.parsed)) ?? [];
    if (!next.length) {
      for (const q of queries) {
        const cache = await client.request("nextmoe", "search", "/v2/catalog/works", {
          params: { q, nsfw: true, view: "full", limit: 5 }, sourceKeys,
        });
        next = itemsOf(cache);
        if (next.length) break;
      }
    }
    let vndb = [];
    if (needsVndbFallback(next)) {
      const id = vndbId(unit.parsed);
      if (id) {
        const cache = await client.request("vndb", "batch_refs", "/kana/vn", {
          body: { filters: ["id", "=", id], fields: VNDB_FIELDS, results: 1 }, sourceKeys,
        });
        vndb = itemsOf(cache);
      } else for (const query of queries) {
        const cache = await client.request("vndb", "search", "/kana/vn", {
          body: { filters: ["search", "=", query], fields: VNDB_FIELDS, sort: "searchrank", results: 5 }, sourceKeys,
        });
        vndb = itemsOf(cache);
        if (vndb.length) break;
      }
    }
    if (!next.length && !vndb.length && bangumiAuth) {
      await client.request("bangumi", "search", "/v0/search/subjects", {
        params: { limit: 5 }, body: { keyword: queries[0], filter: { type: [4] } }, sourceKeys,
      });
    }
    progress(++done);
  }
  if (!targets.length) progress(0);
  const summary = { target_units: data.units.length, queried_units: targets.length,
    skipped_units: data.units.length - targets.length, metrics: client.metrics };
  log(JSON.stringify(summary));
  return summary;
}

if (direct(import.meta.url)) fetchCache(options()).catch(error => { console.error(error.message); process.exitCode = 1; });
