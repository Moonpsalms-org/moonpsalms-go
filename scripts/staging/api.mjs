import { execWithJsonStdin, queryJson, queryJsonLines } from "./db.mjs";
import { ADAPTER_VERSION, canonical, hash, sleep, SUCCESS } from "./pipeline.mjs";

const credentials = {
  nextmoe: (process.env.NEXTMOE_API_KEY ?? "").trim(),
  bangumi: (process.env.BANGUMI_ACCESS_TOKEN ?? "").trim(),
  vndb: (process.env.VNDB_API_TOKEN ?? "").trim(),
};
const userAgent = (process.env.BANGUMI_USER_AGENT ?? "").trim() ||
  "saya/moonpsalms-go-importer/0.1 (https://github.com/saya/moonpsalms-go)";
export const hasBangumiAuth = Boolean(credentials.bangumi);
const origins = { nextmoe: "https://api.nextmoe.dev", vndb: "https://api.vndb.org", bangumi: "https://api.bgm.tv" };
const lastRequest = new Map();
export const requestIntervals = authenticated => ({ nextmoe: authenticated ? 220 : 1400, vndb: 1600, bangumi: 750 });
const intervals = requestIntervals(Boolean(credentials.nextmoe));
const METADATA_COLUMNS = "cache_id, source, kind, request_key, http_status, result_status, response_hash, meta";

function cacheMetadata(row) {
  return Object.fromEntries(METADATA_COLUMNS.split(", ").map(key => [key, row[key]]));
}

export async function readCacheById(cacheId) {
  if (!Number.isSafeInteger(cacheId) || cacheId < 1) throw new Error("Invalid cache_id");
  const row = (await queryJson(`SELECT * FROM api_cache WHERE cache_id = ${cacheId}`))[0];
  if (!row) throw new Error(`Cache disappeared: ${cacheId}`);
  return row;
}

// API responses are untrusted; remove credential values and authentication fields before persistence.
export function scrub(value) {
  if (Array.isArray(value)) return value.map(scrub);
  if (value && typeof value === "object") return Object.fromEntries(Object.entries(value)
    .filter(([key]) => !/^(authorization|access_token|api_key|token|password|secret)$/i.test(key))
    .map(([key, entry]) => [key, scrub(entry)]));
  if (typeof value === "string") for (const secret of Object.values(credentials).filter(Boolean)) value = value.replaceAll(secret, "[redacted]");
  return value;
}

export const CACHE_WRITE_SQL = `
WITH incoming AS (SELECT {{json}} AS d), protected AS (
  UPDATE api_cache c SET meta = c.meta || (i.d->'meta')
  FROM incoming i WHERE c.source = i.d->>'source' AND c.kind = i.d->>'kind'
    AND c.request_key = i.d->>'request_key' AND (i.d->>'transient')::boolean
    AND c.result_status IN ('ok', 'empty') RETURNING c.*
), written AS (
  INSERT INTO api_cache (source, kind, request_key, http_status, result_status,
    response_hash, request, response, meta)
  SELECT d->>'source', d->>'kind', d->>'request_key', (d->>'http_status')::int,
    d->>'result_status', d->>'response_hash', d->'request', d->'response', d->'meta'
  FROM incoming WHERE NOT (d->>'transient')::boolean
  ON CONFLICT (source, kind, request_key) DO UPDATE SET
    http_status = EXCLUDED.http_status, result_status = EXCLUDED.result_status,
    response_hash = EXCLUDED.response_hash, request = EXCLUDED.request,
    response = EXCLUDED.response, meta = api_cache.meta || EXCLUDED.meta, fetched_at = NOW()
  RETURNING *
) SELECT COALESCE((SELECT to_jsonb(p) FROM protected p), (SELECT to_jsonb(w) FROM written w), 'null'::jsonb);
`;

export function cacheRecord(source, kind, request, httpStatus, response, meta = {}, failure = null) {
  const status = failure ? "error" : httpStatus === 429 ? "rate_limited" :
    [401, 403].includes(httpStatus) ? "auth_error" : httpStatus === 404 ? "not_found" :
    httpStatus >= 200 && httpStatus < 300 ?
      ((source === "nextmoe" && Array.isArray(response.items) && !response.items.length) ||
       (source === "vndb" && !response.results?.length) ||
       (source === "bangumi" && Array.isArray(response.data) && !response.data.length) ? "empty" : "ok") : "error";
  const transient = Boolean(failure) || httpStatus === 429 || httpStatus >= 500;
  return { source, kind, request_key: hash(request), request: scrub(request), http_status: httpStatus,
    result_status: status, response: scrub(response),
    response_hash: hash({ http_status: httpStatus, result_status: status, response: scrub(response) }),
    transient, meta: scrub({ ...meta, ...(transient ? { last_error: failure ?? `HTTP_${httpStatus}`, last_attempt_at: new Date().toISOString() } : {}) }) };
}

export async function persistCache(record) {
  return JSON.parse(await execWithJsonStdin(CACHE_WRITE_SQL, scrub(record)));
}

export async function createClient({ refresh = false, verbose = false } = {}) {
  const known = new Map();
  const byId = new Map();
  const remember = row => {
    const metadata = cacheMetadata(row);
    known.set(`${metadata.source}:${metadata.kind}:${metadata.request_key}`, metadata);
    byId.set(metadata.cache_id, metadata);
    return metadata;
  };
  const metrics = { network_requests: 0, cache_hits: 0, failures: 0, metadata_rows: 0, response_reads: 0 };
  await queryJsonLines(`SELECT to_jsonb(c) FROM (SELECT ${METADATA_COLUMNS} FROM api_cache) c ORDER BY cache_id;`, row => {
    remember(row); metrics.metadata_rows++;
  });
  async function getCached(cacheId, { needResponse = true } = {}) {
    const metadata = byId.get(cacheId);
    if (!metadata) throw new Error(`Unknown cached request: ${cacheId}`);
    if (!needResponse) return metadata;
    metrics.response_reads++;
    // A returned body belongs only to this caller and is never retained in the client maps.
    const row = await readCacheById(cacheId);
    remember(row);
    return row;
  }
  async function request(source, kind, endpoint, { params = {}, body = null, sourceKeys = [], needResponse = true } = {}) {
    if (source === "bangumi" && kind === "search" && !hasBangumiAuth) throw new Error("Bangumi keyword search requires authentication");
    const descriptor = { adapter_version: ADAPTER_VERSION, endpoint, method: body ? "POST" : "GET",
      params, body, visibility: credentials[source] ? "auth" : "anon" };
    const identity = `${source}:${kind}:${hash(descriptor)}`;
    const previous = known.get(identity);
    const keys = [...new Set([...(previous?.meta?.unit_source_keys ?? []), ...sourceKeys])].sort();
    if (!refresh && previous && SUCCESS.has(previous.result_status)) {
      metrics.cache_hits++;
      if (canonical(keys) !== canonical(previous.meta?.unit_source_keys ?? [])) {
        const updated = JSON.parse(await execWithJsonStdin(`WITH updated AS (UPDATE api_cache
          SET meta = meta || jsonb_build_object('unit_source_keys', {{json}}->'keys')
          WHERE cache_id = ({{json}}->>'id')::bigint RETURNING ${METADATA_COLUMNS})
          SELECT to_jsonb(updated) FROM updated;`, { id: previous.cache_id, keys }));
        remember(updated);
      }
      return getCached(previous.cache_id, { needResponse });
    }
    const url = new URL(endpoint, origins[source]);
    for (const key of Object.keys(params).sort()) url.searchParams.set(key, String(params[key]));
    const headers = { Accept: "application/json", "User-Agent": userAgent };
    if (body) headers["Content-Type"] = "application/json";
    if (credentials[source]) headers.Authorization = `${source === "vndb" ? "Token" : "Bearer"} ${credentials[source]}`;
    let record;
    for (let attempt = 0; attempt < 3; attempt++) {
      await sleep(Math.max(0, intervals[source] - (Date.now() - (lastRequest.get(source) ?? 0))));
      lastRequest.set(source, Date.now());
      let retry = 0;
      try {
        metrics.network_requests++;
        const response = await fetch(url, { method: descriptor.method, headers,
          body: body ? JSON.stringify(body) : undefined, signal: AbortSignal.timeout(30000), redirect: "error" });
        const text = await response.text();
        let payload;
        try { payload = JSON.parse(text); } catch { payload = { error: "non_json_response" }; }
        const retryAfter = response.headers.get("retry-after");
        retry = retryAfter ? (Number.isFinite(Number(retryAfter)) ? Number(retryAfter) * 1000 : Date.parse(retryAfter) - Date.now()) : 2000 * 2 ** attempt;
        if (!Number.isFinite(retry)) retry = 2000 * 2 ** attempt;
        record = cacheRecord(source, kind, descriptor, response.status, payload,
          { unit_source_keys: keys, ...(retryAfter ? { retry_after: retryAfter } : {}),
            ...(response.headers.get("etag") ? { etag: response.headers.get("etag") } : {}) });
      } catch (error) {
        record = cacheRecord(source, kind, descriptor, 0, {}, { unit_source_keys: keys },
          error.name === "TimeoutError" ? "timeout" : "network_error");
        retry = 2000 * 2 ** attempt;
      }
      if (!record.transient || attempt === 2) break;
      await sleep(Math.min(60000, Math.max(1000, retry)));
    }
    if (!SUCCESS.has(record.result_status)) metrics.failures++;
    const saved = await persistCache(record);
    if (saved) remember(saved);
    if (verbose || !SUCCESS.has(record.result_status)) console.log(JSON.stringify({ source, kind,
      status: record.http_status, result_status: record.result_status, cache_id: saved?.cache_id ?? null,
      protected: Boolean(saved && record.transient), targets: keys.length }));
    const result = saved ?? { ...record, cache_id: null };
    return needResponse ? result : cacheMetadata(result);
  }
  return { request, getCached, metrics };
}
