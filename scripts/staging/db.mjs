import { spawn } from "node:child_process";
import { randomBytes } from "node:crypto";
import { readFile } from "node:fs/promises";
import { StringDecoder } from "node:string_decoder";

export const PG_CONTAINER = process.env.STAGING_PG_CONTAINER ||
  "46a6198748eca707fc4a6bf5cbc85ac2d2982f0fae0a95f7bccc692a2f29eebb";
export const PG_DB = process.env.STAGING_PG_DB || "moonpsalms_staging";
export const PG_USER = process.env.STAGING_PG_USER || "root";

// This task is authorized to write only this database, including with overrides.
if (PG_DB !== "moonpsalms_staging") {
  throw new Error("STAGING_PG_DB must be moonpsalms_staging");
}

function psqlArgs(database = PG_DB) {
  return ["exec", "-i", PG_CONTAINER, "psql", "-U", PG_USER, "-d", database,
    "-X", "--no-password", "-v", "ON_ERROR_STOP=1", "-qAt"];
}

function psql(sql, database = PG_DB) {
  return new Promise((resolve, reject) => {
    const child = spawn("docker", psqlArgs(database), { stdio: ["pipe", "pipe", "pipe"] });
    const output = [];
    const errors = [];
    child.stdout.on("data", chunk => output.push(chunk));
    child.stderr.on("data", chunk => errors.push(chunk));
    child.on("error", reject);
    // psql can close stdin early after an SQL error; report its actual error on close.
    child.stdin.on("error", error => {
      if (error.code !== "EPIPE") reject(error);
    });
    child.on("close", code => {
      if (code === 0) resolve(Buffer.concat(output).toString("utf8").trim());
      else reject(new Error(`psql exited ${code}: ${Buffer.concat(errors).toString("utf8").trim()}`));
    });
    child.stdin.end(sql);
  });
}

export async function ensureDatabase() {
  // postgres is used solely for its catalog and CREATE DATABASE; no tables there are read or written.
  await psql(`SELECT format('CREATE DATABASE %I', 'moonpsalms_staging')
WHERE NOT EXISTS (SELECT FROM pg_database WHERE datname = 'moonpsalms_staging')
\\gexec
`, "postgres");
}

export function execSql(sql) {
  return psql(sql);
}

export async function applySchema(sqlPath) {
  return execSql(await readFile(sqlPath, "utf8"));
}

export async function queryJson(sql) {
  const query = sql.trim().replace(/;+$/, "");
  const output = await execSql(`SELECT COALESCE(jsonb_agg(to_jsonb(result)), '[]'::jsonb)
FROM (${query}) result;`);
  return JSON.parse(output);
}

/** Replace {{json}} with a single-row JSONB subquery. SQL templates are trusted code.
 * JSON is sent as CSV COPY data through stdin, never interpolated as SQL or shell code.
 * Rollback mode runs the identical SQL and returns its evidence without persisting changes.
 */
export async function execWithJsonStdin(sqlTemplate, jsonData, { rollback = false, readOnly = false } = {}) {
  return execSql(jsonStdinSql(sqlTemplate, jsonData, { rollback, readOnly }));
}

function jsonStdinSql(sqlTemplate, jsonData, { rollback = false, readOnly = false } = {}) {
  if (!sqlTemplate.includes("{{json}}")) throw new Error("SQL template needs {{json}}");
  const table = `staging_json_${randomBytes(12).toString("hex")}`;
  const data = JSON.stringify(jsonData);
  if (data === undefined) throw new Error("JSON batch must be serializable");
  const csv = `"${data.replaceAll('"', '""')}"`;
  const sql = sqlTemplate.replaceAll("{{json}}", `(SELECT payload FROM pg_temp.${table})`);
  return `BEGIN;
SET LOCAL standard_conforming_strings = on;
CREATE TEMP TABLE ${table} (payload JSONB NOT NULL) ON COMMIT ${readOnly ? "PRESERVE ROWS" : "DROP"};
COPY pg_temp.${table} (payload) FROM STDIN WITH (FORMAT csv);
${csv}
\\.
${readOnly ? "COMMIT; BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY;" : ""}
${sql}
${rollback ? "ROLLBACK" : "COMMIT"};
`;
}

/** Consume one JSON value per output line; stdout is never collected into one buffer.
 * With JSON input, prepare the session-local input table before the read-only snapshot.
 * Callers finish consuming only after psql has successfully committed or rolled back.
 */
export async function queryJsonLines(sql, onRow, { jsonData, readOnly = true, rollback = false } = {}) {
  if (typeof onRow !== "function") throw new Error("queryJsonLines needs an onRow callback");
  const input = jsonData === undefined ?
    `${readOnly ? "BEGIN TRANSACTION ISOLATION LEVEL REPEATABLE READ READ ONLY" : "BEGIN"};\n${sql}\n${rollback ? "ROLLBACK" : "COMMIT"};\n` :
    jsonStdinSql(sql, jsonData, { readOnly, rollback });
  const child = spawn("docker", psqlArgs(), { stdio: ["pipe", "pipe", "pipe"] });
  let stderr = "";
  let processError;
  child.stderr.setEncoding("utf8");
  child.stderr.on("data", text => { stderr = (stderr + text).slice(-65536); });
  child.stdin.on("error", error => { if (error.code !== "EPIPE") processError = error; });
  const closed = new Promise(resolve => {
    child.on("error", error => { processError = error; });
    child.on("close", (code, signal) => resolve({ code, signal }));
  });
  child.stdin.end(input);
  let count = 0;
  const decoder = new StringDecoder("utf8");
  let pending = "";
  async function consume(line) {
    if (!line.trim()) return;
    let row;
    try { row = JSON.parse(line); }
    catch { throw new Error(`Invalid JSON from psql at output row ${count + 1}`); }
    await onRow(row);
    count++;
  }
  try {
    // JSON strings may contain literal U+2028/U+2029. Split only on LF, since readline
    // also treats those valid JSON string characters as record separators.
    for await (const chunk of child.stdout) {
      pending += decoder.write(chunk);
      let start = 0;
      let end;
      while ((end = pending.indexOf("\n", start)) !== -1) {
        await consume(pending.slice(start, end));
        start = end + 1;
      }
      pending = pending.slice(start);
    }
    pending += decoder.end();
    if (pending) await consume(pending);
  } catch (error) {
    child.kill("SIGTERM");
    await closed;
    throw error;
  }
  const { code, signal } = await closed;
  if (processError) throw processError;
  if (code !== 0) throw new Error(`psql exited ${code ?? signal}: ${stderr.trim()}`);
  return count;
}
