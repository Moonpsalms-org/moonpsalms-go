#!/usr/bin/env node
import { fileURLToPath } from "node:url";
import { ensureDatabase, applySchema, queryJson, PG_DB } from "./db.mjs";

try {
  await ensureDatabase();
  await applySchema(fileURLToPath(new URL("schema.sql", import.meta.url)));
  const objects = await queryJson(`SELECT c.relname AS name,
    CASE c.relkind WHEN 'r' THEN 'table' WHEN 'v' THEN 'view' END AS type
    FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relkind IN ('r', 'v') ORDER BY type, name`);
  console.log(JSON.stringify({ database: PG_DB, objects }, null, 2));
} catch (error) {
  console.error(`Staging initialization failed: ${error.message}`);
  process.exitCode = 1;
}
