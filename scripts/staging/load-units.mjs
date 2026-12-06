#!/usr/bin/env node
import { createHash } from "node:crypto";
import { readFile } from "node:fs/promises";
import path from "node:path";
import { pathToFileURL, fileURLToPath } from "node:url";
import { parseArgs } from "node:util";
import { execWithJsonStdin } from "./db.mjs";

export const DEFAULT_INPUT = fileURLToPath(new URL("../../data/openlist_parsed.jsonl", import.meta.url));

export function normalizedPath(value) {
  if (typeof value !== "string" || !value.startsWith("/") || value.includes("\0")) {
    throw new Error("OpenList paths must be absolute paths without NUL");
  }
  const segments = value.split("/").filter(Boolean);
  if (segments.some(segment => segment === "." || segment === "..")) {
    throw new Error(`Dot segments are not allowed in OpenList paths: ${value}`);
  }
  // Preserve case, Unicode, spaces, percent signs and filename punctuation exactly.
  return `/${segments.join("/")}`;
}

function archiveGroup(name) {
  let match = name.match(/^(.+?)[._-]part0*(\d+)\.(rar|7z|zip)$/i);
  if (match) return { name: `${match[1]}.${match[3].toLowerCase()}`, part: Number(match[2]) };
  match = name.match(/^(.+?)\.(rar|7z|zip)\.0*(\d+)$/i);
  return match ? { name: `${match[1]}.${match[2].toLowerCase()}`, part: Number(match[3]) } : null;
}

export function sourceKey(parsed) {
  const dir = normalizedPath(parsed.dir);
  if (!Array.isArray(parsed.files) || parsed.files.length === 0) throw new Error("Unit has no files");
  const groupKeys = new Set();
  const partNumbers = new Set();
  let hasGroup = false;
  for (const file of parsed.files) {
    const exactPath = normalizedPath(file.path);
    if (typeof file.name !== "string" || file.name.includes("/") ||
        path.posix.dirname(exactPath) !== dir || path.posix.basename(exactPath) !== file.name) {
      throw new Error(`File path/name/dir disagree: ${file.path}`);
    }
    if (!Number.isSafeInteger(file.part_no) || file.part_no < 1 || partNumbers.has(file.part_no)) {
      throw new Error(`Invalid or duplicate part number: ${file.path}`);
    }
    partNumbers.add(file.part_no);
    const group = archiveGroup(file.name);
    if (group) {
      hasGroup = true;
      if (group.part !== file.part_no) throw new Error(`Part number disagrees with filename: ${file.path}`);
      groupKeys.add(`openlist:multipart:${dir === "/" ? "" : dir}/${group.name}`);
    } else {
      groupKeys.add(`openlist:${exactPath}`);
    }
  }
  if (groupKeys.size !== 1 || (parsed.files.length > 1 && !hasGroup)) {
    throw new Error(`Files do not form one stable archive group: ${dir}`);
  }
  return [...groupKeys][0];
}

export function inferMountScope(parsed) {
  const segments = normalizedPath(parsed.files[0].path).split("/").filter(Boolean);
  // Cloudflare stores separately replaceable annual mounts beneath its namespace.
  const depth = segments[0] === "Cloudflare" && /^\d{4}$/.test(segments[1] ?? "") ? 2 : 1;
  return `/${segments.slice(0, depth).join("/")}`;
}

export function inScope(filePath, scope) {
  return filePath === scope || filePath.startsWith(`${scope}/`);
}

function stableJson(value) {
  if (Array.isArray(value)) return `[${value.map(stableJson).join(",")}]`;
  if (value !== null && typeof value === "object") {
    return `{${Object.keys(value).sort().map(key => `${JSON.stringify(key)}:${stableJson(value[key])}`).join(",")}}`;
  }
  return JSON.stringify(value);
}

function sortedFiles(files) {
  return [...files].sort((a, b) => a.part_no - b.part_no ||
    (stableJson(a) < stableJson(b) ? -1 : stableJson(a) > stableJson(b) ? 1 : 0));
}

export function inputHash(parsed) {
  const { unit_id: ignoredId, files, ...semantic } = parsed;
  semantic.files = sortedFiles(files.map(({ row_id: ignoredRow, ...file }) => file));
  return createHash("sha256").update(stableJson(semantic)).digest("hex");
}

export async function readUnits(input = DEFAULT_INPUT) {
  const text = await readFile(input, "utf8");
  return text.split(/\r?\n/).filter(line => line.trim()).map((line, index) => {
    try { return JSON.parse(line); }
    catch (error) { throw new Error(`Invalid JSONL record ${index + 1}: ${error.message}`); }
  });
}

export function prepareBatch(records, {
  snapshotId = new Date().toISOString(), mountScope, fullSnapshot = false, limit,
} = {}) {
  if (typeof snapshotId !== "string" || snapshotId.trim() === "" || snapshotId.includes("\0")) {
    throw new Error("snapshot-id must be a nonempty string without NUL");
  }
  if (limit !== undefined && (!Number.isSafeInteger(limit) || limit < 1)) throw new Error("limit must be a positive integer");
  if (fullSnapshot && limit !== undefined) throw new Error("--full-snapshot cannot be combined with --limit");
  const scope = mountScope === undefined ? undefined : normalizedPath(mountScope);
  if (scope === "/") throw new Error("mount-scope must name a mount or a narrower prefix");
  // Validate the whole file and detect collisions before limiting or starting any transaction.
  const seen = new Set();
  const all = records.map(parsed => {
    for (const field of ["naming_rule_id", "resource_role", "title_primary"]) {
      if (typeof parsed[field] !== "string" || !parsed[field]) throw new Error(`Missing ${field}`);
    }
    const key = sourceKey(parsed);
    if (seen.has(key)) throw new Error(`Duplicate source_key: ${key}`);
    seen.add(key);
    if (parsed.part_count !== parsed.files.length || parsed.is_multipart !== (parsed.files.length > 1)) {
      throw new Error(`Inconsistent multipart metadata: ${key}`);
    }
    return {
      source_key: key, input_hash: inputHash(parsed), naming_rule_id: parsed.naming_rule_id,
      resource_role: parsed.resource_role, title_primary: parsed.title_primary,
      parsed: { ...parsed, files: sortedFiles(parsed.files) },
    };
  });
  const covered = scope ? all.filter(row => inScope(normalizedPath(row.parsed.files[0].path), scope)) : all;
  const units = limit === undefined ? covered : covered.slice(0, limit);
  const mountScopes = scope ? [scope] : [...new Set(units.map(row => inferMountScope(row.parsed)))].sort();
  // An explicit mount is required to deactivate an entirely empty mount.
  if (units.length === 0 && (!fullSnapshot || !scope)) throw new Error("Empty input requires --full-snapshot and an explicit --mount-scope");
  return { snapshot_id: snapshotId, full_snapshot: fullSnapshot, mount_scopes: mountScopes, units };
}

/** Statements only: execWithJsonStdin owns BEGIN/COPY/COMMIT (or ROLLBACK). */
export const LOAD_SQL = `
LOCK TABLE units IN SHARE ROW EXCLUSIVE MODE;
CREATE TEMP TABLE staging_import_options ON COMMIT DROP AS
SELECT {{json}} AS data;
CREATE TEMP TABLE staging_incoming ON COMMIT DROP AS
SELECT row.* FROM staging_import_options,
jsonb_to_recordset(data->'units') AS row(source_key TEXT, input_hash TEXT,
    naming_rule_id TEXT, resource_role TEXT, title_primary TEXT, parsed JSONB);
ALTER TABLE staging_incoming ADD PRIMARY KEY (source_key);
CREATE TEMP TABLE staging_changed ON COMMIT DROP AS
SELECT u.unit_key FROM units u JOIN staging_incoming i USING (source_key)
WHERE u.input_hash IS DISTINCT FROM i.input_hash;

WITH changed AS (
  UPDATE reviews r SET review_status = 'stale'
  FROM staging_changed c WHERE r.unit_key = c.unit_key RETURNING r.unit_key
) SELECT json_build_object('reviews_marked_stale', COUNT(*)) FROM changed;

INSERT INTO units (source_key, last_seen_snapshot, input_hash, naming_rule_id,
                   resource_role, title_primary, parsed)
SELECT i.source_key, o.data->>'snapshot_id', i.input_hash, i.naming_rule_id,
       i.resource_role, i.title_primary, i.parsed
FROM staging_incoming i CROSS JOIN staging_import_options o
ON CONFLICT (source_key) DO UPDATE SET
    is_active = TRUE, last_seen_snapshot = EXCLUDED.last_seen_snapshot,
    input_hash = EXCLUDED.input_hash, naming_rule_id = EXCLUDED.naming_rule_id,
    resource_role = EXCLUDED.resource_role, title_primary = EXCLUDED.title_primary,
    parsed = EXCLUDED.parsed, updated_at = NOW();

WITH deactivated AS (
  UPDATE units u SET is_active = FALSE, updated_at = NOW()
  FROM staging_import_options o
  WHERE (o.data->>'full_snapshot')::boolean AND u.is_active
    AND EXISTS (SELECT FROM jsonb_array_elements_text(o.data->'mount_scopes') AS s(scope)
      WHERE starts_with(u.source_key, 'openlist:' || s.scope || '/')
         OR starts_with(u.source_key, 'openlist:multipart:' || s.scope || '/'))
    AND NOT EXISTS (SELECT FROM staging_incoming i WHERE i.source_key = u.source_key)
  RETURNING u.unit_key
) SELECT json_build_object('deactivated', COUNT(*)) FROM deactivated;

SELECT json_build_object('snapshot_id', data->>'snapshot_id',
    'imported', (SELECT COUNT(*) FROM staging_incoming),
    'changed', (SELECT COUNT(*) FROM staging_changed), 'mount_scopes', data->'mount_scopes',
    'full_snapshot', data->'full_snapshot', 'total', (SELECT COUNT(*) FROM units),
    'active', (SELECT COUNT(*) FROM units WHERE is_active))
FROM staging_import_options;
`;

export async function loadUnits(records, options = {}) {
  const batch = prepareBatch(records, options);
  return execWithJsonStdin(LOAD_SQL, batch);
}

export function cliOptions(args = process.argv.slice(2)) {
  const { values } = parseArgs({ args, strict: true, options: {
    input: { type: "string" }, "snapshot-id": { type: "string" }, "mount-scope": { type: "string" },
    "full-snapshot": { type: "boolean", default: false }, limit: { type: "string" },
    help: { type: "boolean", short: "h", default: false },
  } });
  return { input: values.input ?? DEFAULT_INPUT, snapshotId: values["snapshot-id"],
    mountScope: values["mount-scope"], fullSnapshot: values["full-snapshot"],
    limit: values.limit === undefined ? undefined : Number(values.limit), help: values.help };
}

if (process.argv[1] && import.meta.url === pathToFileURL(path.resolve(process.argv[1])).href) {
  try {
    const options = cliOptions();
    if (options.help) console.log("Usage: node scripts/staging/load-units.mjs [--input <jsonl>] [--snapshot-id <id>] [--mount-scope <prefix>] [--full-snapshot] [--limit <n>]");
    else console.log(await loadUnits(await readUnits(options.input), options));
  } catch (error) {
    console.error(`Unit import failed: ${error.message}`);
    process.exitCode = 1;
  }
}
