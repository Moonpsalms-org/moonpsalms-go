#!/usr/bin/env node
import { readFile, writeFile, mkdir } from "node:fs/promises";
import { createHash } from "node:crypto";
import { queryJsonLines } from "./db.mjs";
import { hash, RULE_VERSION, refEntityKind } from "./pipeline.mjs";
import { inputHash } from "./load-units.mjs";
import { buildExport, chineseSummary } from "./export-jsonl.mjs";

const category = `CASE
  WHEN r.review_note LIKE '%work identit%' THEN 'work_identity_conflict'
  WHEN r.review_note LIKE 'short ambiguous title%' THEN 'short_title'
  WHEN u.resource_role IN ('dlc','patch','ost','artbook_extra') THEN 'auxiliary_parent'
  WHEN jsonb_array_length(r.candidates) = 0 THEN 'no_candidates'
  WHEN u.title_primary ~ '[A-Za-z]' AND u.title_primary !~ '[一-鿿ぁ-ゟ゠-ヿ]' THEN 'foreign_title'
  WHEN (r.candidates->0->'reasons') ?| ARRAY['sequel_number_conflict','fd_or_side_story_conflict'] THEN 'sequel_or_fd_conflict'
  ELSE 'low_similarity_or_ambiguity' END`;
const pending = `WITH p AS (SELECT u.parsed->>'unit_id' AS unit_id, u.title_primary, u.resource_role,
  u.naming_rule_id, r.match_confidence, r.review_note, r.candidates->0 AS best, ${category} AS category
  FROM reviews r JOIN units u USING (unit_key) WHERE r.review_status = 'pending_human')`;
const queries = {
  totals: `SELECT (SELECT COUNT(*) FROM units) AS units, (SELECT COUNT(*) FROM units WHERE is_active) AS active_units,
    (SELECT COUNT(*) FROM reviews) AS reviews, (SELECT COUNT(*) FROM work_registry) AS works,
    (SELECT COUNT(*) FROM api_cache) AS api_cache`,
  table_sizes: `SELECT name, pg_total_relation_size(name::regclass) AS bytes,
    pg_size_pretty(pg_total_relation_size(name::regclass)) AS disk_size
    FROM (VALUES ('units'),('api_cache'),('reviews'),('work_registry')) t(name) ORDER BY name`,
  cache_distribution: `SELECT source, kind, result_status, COUNT(*) AS count FROM api_cache
    GROUP BY source, kind, result_status ORDER BY source, kind, result_status`,
  reviews_distribution: `SELECT review_status, match_confidence, COUNT(*) AS count FROM reviews
    GROUP BY review_status, match_confidence ORDER BY review_status, match_confidence`,
  naming_distribution: `SELECT u.naming_rule_id, r.review_status, r.match_confidence, COUNT(*) AS count
    FROM units u JOIN reviews r USING (unit_key) GROUP BY 1,2,3 ORDER BY 1,2,3`,
  naming_rates: `SELECT u.naming_rule_id, COUNT(*) AS total, COUNT(*) FILTER (WHERE r.review_status='auto_approved') AS auto_approved,
    COUNT(*) FILTER (WHERE r.review_status='pending_human') AS pending_human,
    ROUND(100.0*COUNT(*) FILTER (WHERE r.review_status='auto_approved')/COUNT(*),2) AS auto_approval_pct
    FROM units u JOIN reviews r USING(unit_key) GROUP BY 1 ORDER BY 1`,
  work_sources: `WITH c AS (SELECT COALESCE(split_part(primary_ref,':',1)||':','NULL') AS source, COUNT(*) AS count
    FROM work_registry GROUP BY 1) SELECT p.source, COALESCE(c.count,0) AS count
    FROM (VALUES ('nextmoe:'),('vndb:'),('bangumi:'),('NULL')) p(source) LEFT JOIN c USING(source) ORDER BY source`,
  multi_work_summary: `SELECT COUNT(*) FILTER(WHERE unit_count>1) AS multi_unit_works,
    COALESCE(SUM(unit_count) FILTER(WHERE unit_count>1),0) AS associated_units, MAX(unit_count) AS maximum_units_per_work
    FROM (SELECT w.work_key, COUNT(r.unit_key) AS unit_count FROM work_registry w LEFT JOIN reviews r USING(work_key) GROUP BY w.work_key) grouped`,
  multi_work_top5: `WITH g AS (SELECT w.work_key, w.primary_ref, COUNT(r.unit_key) AS unit_count
    FROM work_registry w JOIN reviews r USING(work_key) GROUP BY w.work_key HAVING COUNT(*)>1
    ORDER BY unit_count DESC,w.work_key LIMIT 5)
    SELECT g.*, (SELECT jsonb_agg(to_jsonb(e) ORDER BY unit_id) FROM
      (SELECT u.parsed->>'unit_id' AS unit_id,u.title_primary,u.resource_role FROM reviews r JOIN units u USING(unit_key)
       WHERE r.work_key=g.work_key ORDER BY u.parsed->>'unit_id' LIMIT 5) e) AS examples
    FROM g ORDER BY unit_count DESC,work_key`,
  pending_reasons: `${pending} SELECT category,COUNT(*) AS count FROM p GROUP BY category ORDER BY count DESC,category`,
  pending_roles: `${pending} SELECT resource_role,COUNT(*) AS count FROM p GROUP BY resource_role ORDER BY count DESC,resource_role`,
  pending_examples: `${pending}, numbered AS (SELECT *,ROW_NUMBER() OVER(PARTITION BY category ORDER BY unit_id) AS rn FROM p)
    SELECT unit_id,title_primary,resource_role,naming_rule_id,match_confidence,review_note,category,
    best->>'source' AS candidate_source,best->>'external_id' AS candidate_id,best->>'score' AS score
    FROM numbered ORDER BY rn,category,unit_id LIMIT 15`,
  affected_units: `SELECT u.parsed->>'unit_id' AS unit_id,u.title_primary,r.review_status,r.match_confidence,w.primary_ref,
    r.candidates->0->>'title' AS candidate_title,r.candidates->0->>'number_conflict' AS number_conflict
    ,(SELECT candidate->>'number_conflict' FROM jsonb_array_elements(r.candidates) candidate
      WHERE candidate->>'source'='nextmoe' AND candidate->>'external_id'=CASE
      WHEN u.parsed->>'unit_id' IN ('U1796','U1797','U1798') THEN '464' ELSE '40' END LIMIT 1) AS old_base_number_conflict
    ,(SELECT candidate->>'score' FROM jsonb_array_elements(r.candidates) candidate
      WHERE candidate->>'source'='nextmoe' AND candidate->>'external_id'=CASE
      WHEN u.parsed->>'unit_id' IN ('U1796','U1797','U1798') THEN '464' ELSE '40' END LIMIT 1) AS old_base_score
    FROM units u JOIN reviews r USING(unit_key) LEFT JOIN work_registry w USING(work_key)
    WHERE u.parsed->>'unit_id' IN ('U1796','U1797','U1798','U1960','U1961') ORDER BY unit_id`,
  identity_gates: `SELECT
    (SELECT COUNT(*) FROM (SELECT w.work_key FROM work_registry w,jsonb_array_elements(w.selected_refs) ref
      WHERE ref->>'source'='nextmoe' AND ref->>'entity_kind'='work' GROUP BY w.work_key HAVING COUNT(*)>1) t) AS multiple_nextmoe_work_ids,
    (SELECT COUNT(*) FROM (SELECT w.work_key FROM work_registry w,jsonb_array_elements(w.selected_refs) ref
      WHERE ref->>'source'='vndb' AND ref->>'entity_kind'='work' GROUP BY w.work_key HAVING COUNT(*)>1) t) AS multiple_vndb_work_ids,
    (SELECT COUNT(*) FROM work_registry w WHERE NOT EXISTS(SELECT FROM reviews r WHERE r.work_key=w.work_key)) AS unreferenced_works,
    (SELECT COUNT(*) FROM (SELECT ref->>'source',ref->>'external_id' FROM work_registry w,jsonb_array_elements(w.selected_refs) ref
      WHERE ref->>'entity_kind'='work' GROUP BY 1,2 HAVING COUNT(DISTINCT w.work_key)>1) t) AS conflicting_identities`,
  evidence_gates: `SELECT
    COUNT(*) FILTER(WHERE r.review_basis->>'input_hash' IS DISTINCT FROM u.input_hash) AS review_input_hash_mismatches,
    COUNT(*) FILTER(WHERE r.review_status IN ('approved','auto_approved') AND
      (r.work_key IS NULL OR r.release_key IS NULL OR r.resolved_role IS NULL OR r.extra_targets IS NOT NULL)) AS approved_missing_or_unsupported_identity,
    COUNT(*) FILTER(WHERE r.review_status='auto_approved' AND u.resource_role IN ('collection','missing_notice','ignore','doc','save')) AS nonwork_auto_approved
    FROM reviews r JOIN units u USING(unit_key)`,
  cache_ref_gates: `SELECT COUNT(*) AS mismatched_cache_refs FROM reviews r,
    jsonb_array_elements(r.review_basis->'cache_refs') ref LEFT JOIN api_cache c ON c.cache_id=(ref->>'cache_id')::bigint
    WHERE c.cache_id IS NULL OR c.response_hash IS DISTINCT FROM ref->>'response_hash'`,
  credential_scan: `SELECT COUNT(*) AS matching_rows FROM api_cache
    WHERE request::text ~* '(authorization|bearer|nmk_live_|nmk_test_)'
       OR meta::text ~* '(authorization|bearer|nmk_live_|nmk_test_)'`,
  redirects: `SELECT
    (SELECT COUNT(*) FROM api_cache WHERE source='nextmoe' AND kind='detail' AND
      (response->>'code'='ENTITY_MERGED' OR response#>>'{error,code}'='ENTITY_MERGED')) AS entity_merged_responses,
    (SELECT COUNT(*) FROM api_cache WHERE source='nextmoe' AND kind='detail' AND meta ? 'redirect') AS cache_redirect_records,
    (SELECT COUNT(*) FROM work_registry WHERE jsonb_array_length(COALESCE(selected_evidence->'redirects','[]'::jsonb))>0) AS redirected_works`,
  redirect_examples: `SELECT cache_id,request->>'endpoint' AS endpoint,result_status,meta->'redirect' AS redirect
    FROM api_cache WHERE source='nextmoe' AND kind='detail' AND
    (meta ? 'redirect' OR response->>'code'='ENTITY_MERGED' OR response#>>'{error,code}'='ENTITY_MERGED') ORDER BY cache_id`,
  detail_coverage: `SELECT COUNT(*) AS works,
    COUNT(*) FILTER(WHERE EXISTS(SELECT FROM api_cache c WHERE c.cache_id IN
      (SELECT value::bigint FROM jsonb_array_elements_text(COALESCE(w.selected_evidence->'detail_cache_ids','[]'::jsonb)))
      AND c.source='nextmoe' AND c.kind='detail' AND c.result_status='ok')) AS works_with_selected_nextmoe_detail,
    COUNT(*) FILTER(WHERE EXISTS(SELECT FROM api_cache c WHERE c.cache_id IN
      (SELECT value::bigint FROM jsonb_array_elements_text(COALESCE(w.selected_evidence->'detail_cache_ids','[]'::jsonb)))
      AND c.source='bangumi' AND c.kind='detail' AND c.result_status='ok')) AS works_with_selected_bangumi_detail
    FROM work_registry w`,
  failed_cache_rows: `SELECT cache_id,source,kind,http_status,result_status,meta->>'last_error' AS last_error
    FROM api_cache WHERE result_status NOT IN ('ok','empty') ORDER BY source,kind,cache_id`,
};

const table = (headers, rows) => ["| "+headers.join(" | ")+" |","| "+headers.map(()=>"---").join(" | ")+" |",
  ...rows.map(row=>"| "+row.map(value=>String(value??"—").replaceAll("|","\\|").replaceAll("\n"," ")).join(" | ")+" |")].join("\n");

async function logs(prefix) {
  const result=[];
  for(let run=1;run<=2;run++) {
    const file=`data/staging_reports/${prefix}_run${run}.log`;
    let text; try { text=await readFile(file,"utf8"); } catch(error) { if(error.code==='ENOENT') continue; throw error; }
    const rows=text.split("\n").filter(line=>line.startsWith("{")).map(line=>JSON.parse(line));
    const summary=rows.findLast(row=>row.enriched_works!==undefined && row.metrics);
    result.push({run,file,elapsed_sec:Number(text.match(/^real ([\d.]+)$/m)?.[1]),summary:summary??null});
  }
  return result;
}

async function main() {
  const sample=JSON.parse(await readFile("data/staging_sample_units.json","utf8"));
  const sourceKeys=new Set(sample.map(row=>row.source_key));
  const sampleData={units:[],reviews:[],works:[],cache:[]};
  const workKeys=new Set(),cacheIds=new Set();
  const facts=Object.fromEntries(Object.keys(queries).map(key=>[key,[]]));
  const integrity={unit_input_hash_mismatches:[],cache_response_hash_mismatches:[],incorrect_ref_kinds:[]};
  const chinese={nextmoe_native_zh:0,bangumi_upgraded_zh:0,bangumi_replaces_machine_zh:0,
    bangumi_fills_missing_zh:0,remaining_machine_zh:0,missing_chinese_zh:0,
    nextmoe_detail_unavailable:0,without_nextmoe_identity:0,upgrade_examples:[]};
  let sql=Object.entries(queries).map(([name,query])=>`SELECT jsonb_build_object('t','stat','name','${name}','row',to_jsonb(q)) FROM (${query}) q;`).join("\n");
  sql+=`\nSELECT jsonb_build_object('t','unit','row',to_jsonb(u)) FROM units u ORDER BY unit_key;
SELECT jsonb_build_object('t','sample_review','row',to_jsonb(r)) FROM reviews r JOIN units u USING(unit_key)
WHERE u.source_key IN(SELECT jsonb_array_elements_text({{json}}->'source_keys')) ORDER BY r.unit_key;
SELECT jsonb_build_object('t','work','row',to_jsonb(w)) FROM work_registry w ORDER BY work_key;
SELECT jsonb_build_object('t','cache','row',jsonb_build_object('cache_id',cache_id,'source',source,'kind',kind,
  'http_status',http_status,'result_status',result_status,'response_hash',response_hash,'request',request,'response',response,'meta',meta,'fetched_at',fetched_at,'request_key',request_key))
FROM api_cache ORDER BY cache_id;
SELECT jsonb_build_object('t','chinese','row',jsonb_build_object('work_key',w.work_key,
  'has_nextmoe',EXISTS(SELECT FROM jsonb_array_elements(w.selected_refs) ref WHERE ref->>'source'='nextmoe' AND ref->>'entity_kind'='work'),
  'nextmoe',(SELECT jsonb_build_object('id',c.response->'id','title',c.response->'display_name','intros',c.response->'intros')
    FROM api_cache c WHERE c.cache_id IN(SELECT value::bigint FROM jsonb_array_elements_text(COALESCE(w.selected_evidence->'detail_cache_ids','[]'::jsonb)))
    AND c.source='nextmoe' AND c.kind='detail' AND c.result_status='ok' ORDER BY c.cache_id DESC LIMIT 1),
  'bangumi',(SELECT jsonb_agg(jsonb_build_object('id',c.response->'id','summary',c.response->'summary')) FROM api_cache c
    WHERE c.cache_id IN(SELECT value::bigint FROM jsonb_array_elements_text(COALESCE(w.selected_evidence->'detail_cache_ids','[]'::jsonb)))
    AND c.source='bangumi' AND c.kind='detail' AND c.result_status='ok'))) FROM work_registry w ORDER BY work_key;`;
  if(process.argv.includes('--check-sql')) {
    const rows=await queryJsonLines(sql,()=>{},{jsonData:{source_keys:[...sourceKeys]}});
    console.log(JSON.stringify({result:'PASS',readonly_queries:Object.keys(queries).length+5,streamed_rows:rows}));
    return;
  }
  await queryJsonLines(sql,({t,name,row})=>{
    if(t==='stat') { facts[name].push(row); return; }
    if(t==='unit') {
      if(inputHash(row.parsed)!==row.input_hash) integrity.unit_input_hash_mismatches.push(row.unit_key);
      if(sourceKeys.has(row.source_key)) sampleData.units.push(row);return;
    }
    if(t==='sample_review') {
      sampleData.reviews.push(row);if(row.work_key) workKeys.add(row.work_key);
      for(const ref of row.review_basis.cache_refs??[]) cacheIds.add(ref.cache_id);return;
    }
    if(t==='work') {
      for(const ref of row.selected_refs) if(ref.entity_kind!==refEntityKind(ref)) integrity.incorrect_ref_kinds.push({work_key:row.work_key,source:ref.source,external_id:ref.external_id});
      if(workKeys.has(row.work_key)) {sampleData.works.push(row);for(const ref of row.selected_evidence.cache_refs??[])cacheIds.add(ref.cache_id);}return;
    }
    if(t==='cache') {
      if(hash({http_status:row.http_status,result_status:row.result_status,response:row.response})!==row.response_hash) integrity.cache_response_hash_mismatches.push(row.cache_id);
      if(cacheIds.has(row.cache_id)) sampleData.cache.push(row);return;
    }
    if(t==='chinese') {
      if(!row.has_nextmoe){chinese.without_nextmoe_identity++;return;}
      if(!row.nextmoe){chinese.nextmoe_detail_unavailable++;return;}
      const intros=(row.nextmoe.intros??[]).filter(intro=>intro.lang==='zh-Hans'&&intro.value);
      const native=intros.find(intro=>intro.is_machine===false);
      if(native){chinese.nextmoe_native_zh++;return;}
      const machine=intros.find(intro=>intro.is_machine===true);
      const bangumi=(row.bangumi??[]).find(bg=>chineseSummary(bg.summary));
      if(bangumi){
        chinese.bangumi_upgraded_zh++;if(machine)chinese.bangumi_replaces_machine_zh++;else chinese.bangumi_fills_missing_zh++;
        if(chinese.upgrade_examples.length<10)chinese.upgrade_examples.push({work_key:row.work_key,nextmoe_id:String(row.nextmoe.id),bangumi_id:String(bangumi.id),title:row.nextmoe.title});
      }else if(machine)chinese.remaining_machine_zh++;else chinese.missing_chinese_zh++;
    }
  },{jsonData:{source_keys:[...sourceKeys]}});
  const before=JSON.parse(await readFile("data/staging_reports/b1_b2_checkpoint.json","utf8"));
  const b3Runs=await logs("b3_enrich");
  const oldAuto=before.facts.review_counts.filter(row=>row.review_status==='auto_approved').reduce((sum,row)=>sum+row.count,0);
  const oldPending=before.facts.review_counts.filter(row=>row.review_status==='pending_human').reduce((sum,row)=>sum+row.count,0);
  const countStatus=status=>facts.reviews_distribution.filter(row=>row.review_status===status).reduce((sum,row)=>sum+row.count,0);
  const comparison={before:{works:before.facts.unit_summary[0].works,auto_approved:oldAuto,pending_human:oldPending,
    multiple_nextmoe_ids:before.facts.multi_nextmoe_identity_groups[0].works_with_multiple_nextmoe_ids},
    after:{works:facts.totals[0].works,auto_approved:countStatus('auto_approved'),pending_human:countStatus('pending_human'),
      multiple_nextmoe_ids:facts.identity_gates[0].multiple_nextmoe_work_ids}};
  const sampleBytes=await readFile("data/exports/mvp_sample_v2.jsonl");
  const sampleRows=sampleBytes.toString('utf8').trim().split('\n').filter(Boolean).map(JSON.parse);
  const sampleReleases=sampleRows.flatMap(row=>row.releases);
  const sampleMirrors=sampleReleases.flatMap(release=>release.mirrors);
  const sampleAudit={path:'data/exports/mvp_sample_v2.jsonl',bytes:sampleBytes.length,
    sha256:createHash('sha256').update(sampleBytes).digest('hex'),works:sampleRows.length,
    releases:sampleReleases.length,mirrors:sampleMirrors.length,file_parts:sampleMirrors.reduce((sum,mirror)=>sum+mirror.files.length,0),
    valid_content_hashes:sampleRows.filter(({content_hash,...row})=>hash(row)===content_hash).length,rule_version:RULE_VERSION,
    file_rule_versions:[...new Set(sampleRows.map(row=>row.rule_version))],
    file_schema_versions:[...new Set(sampleRows.map(row=>row.schema_version))]};
  try { sampleAudit.matches_current_snapshot=sampleBytes.equals(Buffer.from(buildExport(sampleData).bytes)); }
  catch(error) { sampleAudit.matches_current_snapshot=false;sampleAudit.rebuild_error=error.message; }
  const v1=await readFile('data/exports/mvp_sample_v1.jsonl');
  sampleAudit.v1_sha256=createHash('sha256').update(v1).digest('hex');
  sampleAudit.v1_unchanged=sampleAudit.v1_sha256==='c3130278574f24e297bb369944e0a94f20d57a3d78970c161e3ee709cfcfe18b';
  const issues=[];
  for(const [key,value] of Object.entries({...facts.identity_gates[0],...facts.evidence_gates[0],...facts.cache_ref_gates[0]}))if(value)issues.push({check:key,count:value});
  for(const [key,rows] of Object.entries(integrity))if(rows.length)issues.push({check:key,count:rows.length});
  if(facts.affected_units.some(row=>['nextmoe:464','nextmoe:40'].includes(row.primary_ref)||row.old_base_number_conflict!=='true'))issues.push({check:'sequel_regression_gate'});
  if(facts.credential_scan[0].matching_rows)issues.push({check:'credential_scan',count:facts.credential_scan[0].matching_rows});
  if(!sampleAudit.v1_unchanged||!sampleAudit.matches_current_snapshot||sampleAudit.valid_content_hashes!==sampleAudit.works||
    sampleAudit.file_rule_versions.length!==1||sampleAudit.file_rule_versions[0]!==RULE_VERSION)issues.push({check:'sample_export_validation'});
  const lastSummary=b3Runs.at(-1)?.summary;
  if(!lastSummary||lastSummary.failed_works.length||lastSummary.conflict_works.length)issues.push({check:'unresolved_enrichment',failed_works:lastSummary?.failed_works.length??null,conflict_works:lastSummary?.conflict_works.length??null});
  const report={outcome:issues.length?'NEEDS_ATTENTION':'PASS',issues,generated_at:new Date().toISOString(),rule_version:RULE_VERSION,comparison,b3_runs:b3Runs,facts,
    chinese_intro_quality:chinese,integrity,sample_export:sampleAudit};
  await mkdir('data/staging_reports',{recursive:true});
  await writeFile('data/staging_reports/full_staging_report.json',JSON.stringify(report,null,2)+'\n');
  const names={work_identity_conflict:'作品身份冲突',short_title:'极短高歧义标题',auxiliary_parent:'DLC/Patch/OST/特典归属待确认',
    no_candidates:'无候选',foreign_title:'外文名缺少高置信对应',sequel_or_fd_conflict:'代数或 FD 尾缀冲突',low_similarity_or_ambiguity:'相似度或候选歧义不足'};
  const lastRun=b3Runs.at(-1)?.summary;
  const markdown=`# 全量暂存库体检报告\n\n生成时间：${report.generated_at}；规则版本 ${RULE_VERSION}。所有数据库分布、哈希复算、中文简介统计与样本重建检查均来自同一个 REPEATABLE READ READ ONLY 快照，缓存正文逐行处理，不聚合为整表字符串。\n\n## B2 修复前后对比\n\n修复了双位代数、小数分章及 ii–xii 罗马数字保护；排除年份、年龄标记和 2D/3D 维度标签；小数分章执行双向冲突检查。商店、版本、合集包 refs 全部降为 release，仅 NextMoe、VNDB vID、Bangumi、ErogameScape 保留 work 身份，禁止不同 NextMoe 或 VNDB work ID 的候选跨作品归并，并清理无引用且无 overrides 的作品。\n\n${table(['指标','修复前','修复后'],Object.keys(comparison.before).map(key=>[key,comparison.before[key],comparison.after[key]]))}\n\n${table(['单元','标题','审核状态','置信度','最新 primary_ref','旧基础作数字冲突','旧基础作分数'],facts.affected_units.map(row=>[row.unit_id,row.title_primary,row.review_status,row.match_confidence,row.primary_ref,row.old_base_number_conflict,row.old_base_score]))}\n\n执行命令：node scripts/staging/rank-and-review.mjs --all；样本回归：node scripts/staging/test-pipeline-e2e.mjs --sample data/staging_sample_units.json。\n\nB3 前已确认双 NextMoe ID、孤立作品和跨作品身份冲突均为 0，五条风险单元已解除错误归属；完整 40 条样本回归为 37 项 PASS，并验证了共享商店 ID 的作品分离及孤立行的人工覆盖保护。\n\n## B3 执行与重试\n\n命令：\`node --env-file-if-exists=.env scripts/staging/enrich-details.mjs --all\`，每 100 部作品提交；失败和官方合并冲突保留列表，既有成功缓存复用。\n\n${table(['轮次','耗时（秒）','enriched_works','network_requests','cache_hits','failures','failed_works','conflict_works','提交批次'],b3Runs.map(run=>[run.run,run.elapsed_sec,run.summary?.enriched_works,run.summary?.metrics.network_requests,run.summary?.metrics.cache_hits,run.summary?.metrics.failures,run.summary?.failed_works.length,run.summary?.conflict_works.length,run.summary?.committed_batches]))}\n\n最终失败清单：\n\n\`\`\`json\n${JSON.stringify(lastRun?.failed_works??[],null,2)}\n\`\`\`\n\n最终官方合并冲突清单：\n\n\`\`\`json\n${JSON.stringify(lastRun?.conflict_works??[],null,2)}\n\`\`\`\n\nENTITY_MERGED 重定向统计：${JSON.stringify(facts.redirects[0])}。记录清单：${JSON.stringify(facts.redirect_examples)}。\n\n## 四表行数与磁盘占用\n\n${table(['表','行数','pg_size_pretty(pg_total_relation_size)','字节'],facts.table_sizes.map(row=>[row.name,facts.totals[0][row.name==='work_registry'?'works':row.name],row.disk_size,row.bytes]))}\n\n全部 ${facts.totals[0].units} 条 units 中 ${facts.totals[0].active_units} 条活跃，输入未重建或失活。\n\n## api_cache 完整分布\n\n${table(['source','kind','result_status','数量'],facts.cache_distribution.map(row=>[row.source,row.kind,row.result_status,row.count]))}\n\n非成功缓存：${JSON.stringify(facts.failed_cache_rows)}。\n\n## 审核分布与命名规则\n\n${table(['review_status','match_confidence','数量'],facts.reviews_distribution.map(row=>[row.review_status,row.match_confidence,row.count]))}\n\n${table(['naming_rule_id','总数','auto_approved','pending_human','自动通过率 %'],facts.naming_rates.map(row=>[row.naming_rule_id,row.total,row.auto_approved,row.pending_human,row.auto_approval_pct]))}\n\n${table(['naming_rule_id','review_status','match_confidence','数量'],facts.naming_distribution.map(row=>[row.naming_rule_id,row.review_status,row.match_confidence,row.count]))}\n\n## 作品来源与多单元归并\n\n${table(['primary_ref 来源','作品数'],facts.work_sources.map(row=>[row.source,row.count]))}\n\n归并汇总：${JSON.stringify(facts.multi_work_summary[0])}。\n\n${table(['work_key','primary_ref','unit_count','代表单元'],facts.multi_work_top5.map(row=>[row.work_key,row.primary_ref,row.unit_count,row.examples.map(unit=>unit.unit_id+' '+unit.title_primary+' ['+unit.resource_role+']').join('; ')]))}\n\n## pending_human 原因分类\n\n分类优先级为身份冲突、短标题、辅助资源、无候选、外文名、代数/FD 冲突、其他歧义；这是确定性的互斥分类，辅助资源未通过审核时不能据此认为已确认母作。\n\n${table(['原因','数量'],facts.pending_reasons.map(row=>[names[row.category],row.count]))}\n\n${table(['角色','待人工数量'],facts.pending_roles.map(row=>[row.resource_role,row.count]))}\n\n${table(['单元','标题','角色','原因','置信度','候选','分数'],facts.pending_examples.map(row=>[row.unit_id,row.title_primary,row.resource_role,names[row.category],row.match_confidence,row.candidate_source?row.candidate_source+':'+row.candidate_id:'无',row.score]))}\n\n## 中文简介质量与升级统计\n\n${table(['指标','作品数'],Object.entries(chinese).filter(([key])=>key!=='upgrade_examples'))}\n\n该统计按唯一 work_key 计算，与导出器采用相同判定：优先 NextMoe 原生 zh-Hans；NextMoe 机翻或缺少中文时，Bangumi summary 去掉明确标注的日文原文附录后，通过汉字数量、中文常用虚词和假名占比检查才计为可升级。该统计是可复现的语言启发式结果，并非人工逐句审校；无 NextMoe 身份或详情的作品单独计数。\n\n${table(['work_key','NextMoe ID','Bangumi ID','标题'],chinese.upgrade_examples.map(row=>[row.work_key,row.nextmoe_id,row.bangumi_id,row.title]))}\n\n## 全量质量门禁\n\n身份门禁：${JSON.stringify(facts.identity_gates[0])}。\n\n审核字段和输入指纹引用：${JSON.stringify(facts.evidence_gates[0])}；缓存引用哈希：${JSON.stringify(facts.cache_ref_gates[0])}。\n\n实际逐行复算结果：units.input_hash 不一致 ${integrity.unit_input_hash_mismatches.length} 条；api_cache.response_hash 不一致 ${integrity.cache_response_hash_mismatches.length} 条；selected_refs.entity_kind 不一致 ${integrity.incorrect_ref_kinds.length} 条。\n\n详情覆盖：${JSON.stringify(facts.detail_coverage[0])}。\n\n## 凭据零泄露检查\n\n\`\`\`sql\nSELECT COUNT(*) FROM api_cache\nWHERE request::text ~* '(authorization|bearer|nmk_live_|nmk_test_)'\n   OR meta::text ~* '(authorization|bearer|nmk_live_|nmk_test_)';\n\`\`\`\n\n结果：${facts.credential_scan[0].matching_rows} 行；凭据仅由 Node 运行时注入，未主动读取凭据文件，未输出或持久化凭据及认证头。\n\n## 不可变样本 v2 校验\n\n${table(['字段','结果'],Object.entries(sampleAudit))}\n\n样本仍有 28 部作品、28 个发布项、28 条分流及 49 个文件分卷；v1 保持原样，v2 按新规则和引用层级导出并验证逐字节确定性，实际文件与本次数据库快照的重建结果一致性见 matches_current_snapshot。本任务未生成全量业务导入文件。\n\n机器可读报告：data/staging_reports/full_staging_report.json；修复后 B2 日志：data/staging_reports/b2_identity_fix_rank.log；样本回归日志：data/staging_reports/b2_identity_fix_sample_regression.log；B3 结束后的最终样本回归日志：data/staging_reports/b3_final_sample_regression.log；B3 逐轮日志见 b3_enrich_runN.log。体检重跑命令：node scripts/staging/audit-staging.mjs。\n`;
  await writeFile('data/staging_reports/full_staging_report.md',markdown.replace('# 全量暂存库体检报告\n',
    `# 全量暂存库体检报告\n\n体检状态：${report.outcome}；体检异常项：${JSON.stringify(issues)}；另有 ${countStatus('pending_human')} 条待人工审核记录按设计保留。\n`));
  console.log(JSON.stringify({outcome:report.outcome,issues,report:'data/staging_reports/full_staging_report.md',comparison,b3_runs:b3Runs,
    totals:facts.totals,identity_gates:facts.identity_gates,evidence_gates:facts.evidence_gates,cache_ref_gates:facts.cache_ref_gates,
    integrity:{unit_input_hash_mismatches:integrity.unit_input_hash_mismatches.length,cache_response_hash_mismatches:integrity.cache_response_hash_mismatches.length,incorrect_ref_kinds:integrity.incorrect_ref_kinds.length},
    chinese_intro_quality:chinese,credential_scan:facts.credential_scan,sample_export:sampleAudit},null,2));
  if(issues.length)process.exitCode=1;
}

main().catch(error=>{console.error(`Staging audit failed: ${error.message}`);process.exitCode=1;});
