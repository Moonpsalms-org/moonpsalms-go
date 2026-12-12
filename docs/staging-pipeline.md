# 离线导入暂存管道

本文档记录 Moonpsalms-go 离线元数据导入管道（`scripts/staging/`）的本地暂存库表结构、归属边界、执行护栏，以及向 Go `cmd/importer`（见[后端架构现状](./architecture.md)）交接的 JSONL v1.0 契约。

暂存库独立于线上业务主库，仅在本地运行，用于承接 OpenList 预处理快照、三方 API 原始响应缓存、规则/LLM/人工审核决策以及稳定作品身份登记；最终作品、资源发布项与 OpenList 分流数据通过版本化 JSONL 交由 Go `cmd/importer` 幂等写入业务主库。

## 1. 部署形态与职责边界

- **数据库隔离**：复用本机现有 Docker PostgreSQL 容器，创建独立数据库 **`moonpsalms_staging`**，不新增容器，与线上业务主库的迁移、备份和重建完全解耦。
- **表数量收敛**：仅保留 **4 张薄表**（`units`、`api_cache`、`work_registry`、`reviews`），不另建可编辑的合并宽表；最终合并字段（标题、简介、封面、外链、字段来源）在导出 JSONL 时按确定性规则现场计算，GUI 排查可按需附加只读 `VIEW`。
- **数据源优先级**：`NextMoe > VNDB > Bangumi`（Hexo 旧站 Markdown / Frontmatter 作为补充证据挂入 `work_registry`，不单独建表）。
- **分流来源**：MVP 直接使用 OpenList 链接（`provider = 'openlist'`），导出时保留来源命名空间、精确路径以及全部分卷的 `page_url` 与顺序；链接域名和临时查询参数不作为永久身份。封面与图库仍遵循业务主库媒体护栏，通过独立 `media_assets` 流程登记。

## 2. 数据流转

```mermaid
flowchart LR
    OL["openlist_parsed.jsonl"] --> U["1. units\n(source_key 稳定定位)"]
    U --> C["2. api_cache\n(search / batch_refs / detail)"]
    U & C --> R["3. reviews\n(候选重排 + 规则/LLM/人工审核)"]
    C & R --> W["4. work_registry\n(稳定 work_key + refs + 人工覆盖)"]
    U & C & R & W --> Export["离线导出校验\n(NextMoe > VNDB > Bangumi 现场合并)"]
    Export --> JSONL["版本化不可变 JSONL\n(每行 1 个 Work + Releases + OpenList 分流)"]
    JSONL --> Go["Go cmd/importer\n(经 works 业务层幂等写入主库 draft)"]
```

## 3. 表结构定义

### 3.1 `units`（OpenList 输入基线）

承接预处理生成的逻辑资源单元。预处理输出的顺序号（`U0001` 等）仅保留在 `parsed` 内用于快照内展示，不作为跨快照主键；跨快照身份由 `unit_key` 与 `source_key` 锚定。

| 列名 | PG 类型 | 约束 / 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `unit_key` | `UUID` | `PRIMARY KEY` | 永久稳定主键 |
| `source_key` | `TEXT` | `UNIQUE NOT NULL` | OpenList 挂载命名空间 + 规范化路径 / 分卷组键 |
| `is_active` | `BOOLEAN` | `NOT NULL DEFAULT TRUE` | 是否存在于最新完整快照（消失置 `false`，不删除记录） |
| `last_seen_snapshot` | `TEXT` | `NOT NULL` | 最近一次见到的快照标识 |
| `input_hash` | `TEXT` | `NOT NULL` | `parsed` 内容指纹，用于检测输入变动 |
| `naming_rule_id` | `TEXT` | `NOT NULL` | 高频筛选列：命名规则分类（`R1`～`R8`） |
| `resource_role` | `TEXT` | `NOT NULL` | 高频筛选列：预处理资源角色（`main`/`dlc`/`patch` 等） |
| `title_primary` | `TEXT` | `NOT NULL` | 高频筛选列：提取主标题 |
| `parsed` | `JSONB` | `NOT NULL` | 完整预处理记录（含快照内 `unit_id`、`files[]`、语言/版本/汉化标签等） |
| `updated_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | 最近更新时间 |

索引：`(is_active, resource_role)`、`(naming_rule_id)`。

### 3.2 `api_cache`（三方请求与原始响应统一缓存）

NextMoe、VNDB、Bangumi 共用一张同构缓存表，按 `(source, kind, request_key)` 唯一存储当前最新有效响应；不保留多版本历史。

| 列名 | PG 类型 | 约束 / 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `cache_id` | `BIGSERIAL` | `PRIMARY KEY` | 缓存行 ID（供 `reviews.review_basis` 与 `work_registry.selected_evidence` 引用） |
| `source` | `TEXT` | `NOT NULL CHECK (IN ('nextmoe','vndb','bangumi'))` | 外部数据源 |
| `kind` | `TEXT` | `NOT NULL CHECK (IN ('search','batch_refs','detail'))` | 请求类别（列表缓存与详情缓存严格分离，互不覆盖） |
| `request_key` | `TEXT` | `NOT NULL` | 端点、方法、完整非敏感参数/请求体、字段集、`nsfw` 档位与适配器版本的规范指纹（不含任何密钥） |
| `http_status` | `INT` | `NOT NULL` | HTTP 状态码 |
| `result_status` | `TEXT` | `NOT NULL CHECK (IN ('ok','empty','not_found','auth_error','rate_limited','error'))` | 语义状态（明确区分 200 空结果、404、鉴权失败与限流/错误） |
| `response_hash` | `TEXT` | `NOT NULL` | 状态码与响应体内容指纹（供导出时校验上游是否变动） |
| `request` | `JSONB` | `NOT NULL` | 非敏感请求参数快照 |
| `response` | `JSONB` | `NOT NULL` | 原始完整响应体 |
| `meta` | `JSONB` | `NOT NULL DEFAULT '{}'` | 可选响应元数据（`etag`、`retry_after`、官方重定向、最近一次失败错误等） |
| `fetched_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | 成功快照抓取时间 |

唯一约束：`UNIQUE (source, kind, request_key)`。

### 3.3 `work_registry`（稳定作品身份与人工覆盖）

维护跨单元聚合后的稳定作品身份、已接受的多源外部引用以及作品级人工覆盖（多个资源单元归属同一作品时仅维护一份覆盖）。

| 列名 | PG 类型 | 约束 / 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `work_key` | `UUID` | `PRIMARY KEY` | 稳定作品导入键（同步持久化至业务主库，保证无外部 ID 的手工作品也具备幂等性） |
| `primary_ref` | `TEXT` | `UNIQUE` | 主外部身份锚（优先级 `nextmoe:<id>` > `vndb:<vID>` > `bangumi:<id>`，纯手工作品为 `NULL`） |
| `selected_refs` | `JSONB` | `NOT NULL DEFAULT '[]'` | 全部已接受外部引用 `[{source, entity_kind, external_id}]`（`entity_kind` 区分 `work`/`release`，避免将 VNDB `rID` 误作作品 ID） |
| `selected_evidence` | `JSONB` | `NOT NULL DEFAULT '{}'` | 选用的 `cache_id` 与可选 Hexo 源文件路径/内容哈希 |
| `overrides` | `JSONB` | `NOT NULL DEFAULT '{}'` | 作品级人工字段覆盖（导出合并时最高优先级） |
| `created_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | 创建时间 |
| `updated_at` | `TIMESTAMPTZ` | `NOT NULL DEFAULT NOW()` | 更新时间 |

### 3.4 `reviews`（候选重排与审核决策）

以 1:1 关系挂载于 `units`，将机器重排建议与人工/最终决策分离，重跑打分不覆盖已有人工决定。

| 列名 | PG 类型 | 约束 / 默认值 | 说明 |
| :--- | :--- | :--- | :--- |
| `unit_key` | `UUID` | `PRIMARY KEY REFERENCES units(unit_key)` | 关联输入单元 |
| `work_key` | `UUID` | `REFERENCES work_registry(work_key)` | 常规单作品归属外键（独立作/Mini-FD 指自身，普通 DLC/Patch 指母作） |
| `release_key` | `TEXT` | | 稳定发布项导入键（用于业务主库 `resource_releases` 幂等） |
| `resolved_role` | `TEXT` | | 审核确认后的最终资源角色（可纠正预处理误判） |
| `extra_targets` | `JSONB` | | 常规记录为 `NULL`；预留给未来真多作合集展开（MVP 导出器拒绝非空值） |
| `match_confidence` | `TEXT` | `CHECK (IN ('high','medium','low','unmatched'))` | 匹配置信度分档（与审核状态解耦） |
| `review_status` | `TEXT` | `NOT NULL CHECK (IN ('pending','auto_approved','pending_llm','llm_suggested','pending_human','approved','rejected','hold','stale'))` | 审核状态（真多作合集默认 `hold`） |
| `decision_source` | `TEXT` | `CHECK (IN ('rule','llm','human'))` | 当前决策来源 |
| `candidates` | `JSONB` | `NOT NULL DEFAULT '[]'` | 全部命中候选 `[{source, external_id, cache_id, rank_raw, score, reasons}]` |
| `review_basis` | `JSONB` | `NOT NULL DEFAULT '{}'` | 审核依据 `{input_hash, rule_version, cache_refs: [{cache_id, response_hash}], llm_model}` |
| `review_note` | `TEXT` | | LLM 判定理由或人工复核备注 |
| `reviewed_at` | `TIMESTAMPTZ` | | 最近审核时间 |

索引：`(review_status)`、`(work_key)`、`(match_confidence)`。

## 4. 采集、匹配与归属规则

1. **按需详情拉取**：先以批量 `refs=`（每批最多 100 条）与列表 `view=full` 搜索建立候选并完成审核，再仅对已选中的去重作品补拉 NextMoe 详情（`screenshots`、`links` 等）及 Bangumi 原条目详情（仅当 NextMoe 的 `zh-Hans` 简介标为 `is_machine: true` 时检查 Bangumi `summary` 是否为原生中文人工文本）。
2. **候选重排原则**：综合标题与代数/FD 尾缀一致性、会社名与发售日交叉印证、以及身份相容前提下的多源 `refs` 完整度打分，规避单源未合并残片排在完整主条目之前的问题；VNDB 关键词搜索显式传 `sort: "searchrank"`；未配置 `BANGUMI_ACCESS_TOKEN` 时禁止启用 Bangumi 关键词搜索。
3. **官方合并重定向与残片区分**：遇到 NextMoe `ENTITY_MERGED` 时保留请求旧 ID 与官方新 ID，保持 `work_key` 稳定；若两端已绑定不同作品或人工锁定映射，直接报冲突转人工处理，不静默合并。
4. **Mini-FD、DLC/Patch 与合集边界**：
   - 在 NextMoe/VNDB 已有独立作品条目且具备实际资源的 Mini-FD，分配独立 `work_key`（MVP 不预建作品关系图）。
   - 普通 DLC 与补丁归属母作品 `work_key`，保留 `dlc`/`patch` 角色；母作不明时置 `pending_human`，不自动创建无资源占位母作。
   - 真多作合集默认置 `hold` 留待人工处理，不阻塞样本闭环。

## 5. 必须锁定的三条执行护栏

1. **完整快照失活门槛**：仅当同一 OpenList 挂载范围的**完整快照成功处理完成**后，才允许在同一事务内将未出现的 `units` 置为 `is_active = false`。跑 20～50 条局部样本、部分分页或中途失败的快照严禁触发失活；失活单元仅停止新导出，不自动删除或禁用线上已有分流。
2. **缓存写保护与导出哈希强校验**：请求遇到 `429`/超时/`5xx` 时，若已有成功缓存行，**仅更新 `meta`**，不得修改 `cache_id`、`response`、`response_hash`、`http_status`、`result_status` 与 `fetched_at`；无既有成功缓存时可直接不建行留待重试。导出前必须在一致数据库快照中实际比对 `units.input_hash` 与 `review_basis` 引用的全部 `api_cache.response_hash`，发生变动一律标 `stale`，不得仅凭旧 `approved` 状态或未变 `cache_id` 放行。
3. **导出硬门禁**：导出白名单仅包含 `review_status IN ('approved', 'auto_approved')` 且 `units.is_active = true` 的记录；强制校验 `work_key`、`release_key`、`resolved_role` 完整、全量 `selected_refs` 不存在同一外部身份跨作品冲突、以及分卷覆盖完整，且 MVP 拒绝 `hold` 与非空 `extra_targets`。任一校验失败直接报错中止，绝不输出残缺 JSONL。

## 6. 版本化 JSONL 交接契约（供 Go `cmd/importer` 消费）

导出脚本在一致数据库快照下生成不可变 JSONL 文件（每行对应 1 部确定的 `Work` 聚合），作为离线暂存层与 Go `cmd/importer` 的唯一交接契约：

- **文件头/行级元信息**：`schema_version`、`snapshot_id`、`rule_version`、`content_hash`
- **作品主体**：稳定 `work_key`、合并后的标题与别名、发售日、制作方、`content_rating`（`sfw`/`nsfw`，可信 R18 冲突阻止自动判 `sfw`）、多语言简介（含语言及人工/机翻标记）、简短字段来源（`field_provenance`）、媒体候选元数据（URL、尺寸、单图色情分级）、`external_refs[]`、派生/人工 `official_links[]`
- **资源与分流**：`releases[]`，每项含稳定 `release_key`、`resource_role`、语言/版本/汉化组/平台备注，以及 `mirrors[]`（`provider: "openlist"`、来源命名空间、精确路径、全部分卷 `page_url` 与顺序）
- **审核依据**：`review_basis`（供导入报告审计追溯）

### 6.1 字段归一化与来源

导出器仅使用通过哈希校验的已审核证据，在内存中完成以下归一化，不回写暂存库；作品级人工覆盖（`overrides`）仍具有最高优先级，但可信 R18 证据禁止将分级覆盖为 `sfw`。

| 字段 | 导出契约 |
| :--- | :--- |
| 外部引用（`external_refs`） | 公共源白名单为 `nextmoe`、`vndb`、`bangumi`、`erogamescape`、`howlongtobeat`、`steam`、`dlsite`、`dmm`、`getchu`；私有源 `curated` 与其他未列入白名单的源不导出。`nextmoe`、`bangumi`、`erogamescape`、`howlongtobeat` 及 VNDB `vID` 属于 `work`，VNDB `rID` 与商店引用属于 `release`。历史 `selected_refs` 同样先过滤、归一化，再参与身份冲突校验与导出。 |
| 标题（`title_primary`、`titles`） | 保留人工标题；中文标题以 ` \| ` 拼接多个译名时取首段，其余段落进入别名。混用 `~` 与 `～` 的标题统一使用 `～`。缺失 `ja` 原名时，优先使用 Bangumi 原名，再从 NextMoe 非机翻别名中寻找日文原名，并记录实际来源。 |
| 别名（`aliases`） | 回收 NextMoe 无语言标签的人工别名，过滤 OST、soundtrack、artbook、fanbook、drama CD、vocal collection、vocal album 等周边名称。按 NFKC、弯引号转直引号、波浪号统一及空白折叠后的比较键去重，排除与主标题相同的别名，保留首次写法并稳定排序；标题中的 `Ⅰ`～`Ⅻ` 补充 ASCII 罗马数字搜索变体，主标题的该搜索变体作为显式例外保留。 |
| 简介（`intros`） | NextMoe、VNDB、Bangumi 正文统一解码 HTML 实体，移除来源尾注、BBCode 标签与 Markdown 转义，规范换行和行尾普通空白，折叠多余空行。NextMoe 日文简介中无假名、至少含 15 个汉字且具有明确中文特征的段落从 `ja` 剥离；回收文本通过原生中文判定时，补充或替换缺失、机翻的 `zh-Hans`，标记为 NextMoe 人工正文。已有人工中文简介保留。 |
| 会社（`companies`） | 角色仅为 `developer` 或 `publisher`，上游 `circle`、`brand` 等其他角色统一归入 `developer`；同名同角色去重并保持原顺序。存在其他会社时，剔除以发行商身份挂名的 DLsite、FANZA、DMM、Steam 纯商店平台；只有商店记录时保留。 |
| 官方链接（`official_links`） | 精选外链并按规范化 URL 去重，自动生成中文 `label`；在判断 `#trial` 标签后剥离输出 URL 的 `#fragment`，保持后台 URL 校验兼容。 |
| 发布项标签（`releases`） | `edition_tags` 不保留 `18禁ゲーム`、`一般ゲーム`、`同人ゲーム`；`Ren'Py rewrite` 一类引擎重写标记从 `localization_groups` 移入 `edition_tags`，标签去重并保持原顺序。 |
| 字段来源（`field_provenance`） | 记录标题、简介、分级、会社等实际合并来源；有别名时 `aliases` 记录主要贡献源，无别名时为 `null`。`official_links` 按归一化后链接的实际来源去重，单源为字符串，多源为排序数组，无链接为 `null`；人工覆盖字段记为 `overrides`。 |

### 6.2 作品分级与日文简介回退

作品分级（`content_rating`）采用保守的多源交叉印证：NextMoe `content_limit: "nsfw"`、任一 release 的 `minage` / `min_age >= 18` 或 `content_rating: "r18"`、VNDB `has_ero: true` / `minage >= 18`、Bangumi `nsfw: true` 均为可信 R18 证据，任一命中即导出 `nsfw`。缺乏明确全年龄正证据时同样导出 `nsfw`。

孤立的 NextMoe 顶层 `content_rating: "r18"` 仅在以下条件全部满足时豁免：`content_limit: "sfw"`，已审核 NextMoe 证据中的 release 均无 R18 标记，Bangumi `nsfw: false`、VNDB `has_ero: false` 或 NextMoe release 明确年龄小于 18 至少命中一项，且该作品全部关联单元的版本标签、修正标签和文件名均不含 `18禁`、`R18`、`無修正`、`无修正`。同作品 NextMoe 列表与详情证据采用一致判断；其他真实 R18 证据仍优先。全年龄分级来源记录提供正证据的 `bangumi`、`vndb` 或 `nextmoe`。

日文原生文本判定要求至少 20 个假名、假名占中日字符比例至少 15%，且不含简体专用高频字与连接词「以及」。当 NextMoe 日文简介缺失、标为机翻、未通过原生文本判定，或至少两处出现日文句号后紧跟半角空格（`。 `）的翻译痕迹时，若已审核 Bangumi 正文通过日文原生判定，则优先采用 Bangumi，标记 `is_machine: false`；明确标为「简介原文」等日文附录的部分可单独参与判定。缓存尚无对应已审核详情或没有可用日文原文时保留当前可用文本；这些规则属于文本启发式判定，不代替人工逐句审校。

### 6.3 精选外链与中文标签

官方链接（`official_links`）收录作品官网、正版商店与官方社媒，同时保留 VNDB 和 Bangumi，并从已接受引用补齐 VNDB、Bangumi、Steam、DLsite 链接；过滤 ErogameScape 及其同名镜像、HowLongToBeat、Wikidata、Wikipedia、Kungal 等资料库域名、已停服的 `*.hp.infoseek.co.jp` 域名及没有具体路径的 `patch.moe` 根首页。URL 仅允许不带用户信息的 HTTP(S)，移除敏感查询参数；输出主机名小写，路径末尾 `index.html` / `index.htm` 归入所在目录，非根路径去除尾斜杠，根路径保留 `/`。在读取原始片段完成 `#trial` 的「体验版 / 补丁」标签判断后，剥离输出 URL 的全部 `#fragment`，以兼容后台 URL 校验。

去重键由去除 `www.` 的小写主机名、规范化路径和查询串组成，协议与 hash 不参与比较；同键保留首个可用 URL，后续 Steam、DLsite 等专项来源可替换原 `nextmoe` 来源。每条链接输出中文标签（`label`）：

| 站点 | 标签 |
| :--- | :--- |
| Steam、DLsite、Ci-en、VNDB、Bangumi | 对应站点名；Ci-en 与 DLsite 商店分开识别。 |
| X / Twitter、微博 | `官方 X`、`官方微博`。 |
| YouTube、Bilibili、BOOTH、itch.io、Facebook、Instagram | 对应平台名。 |
| DMM 商店、JAST、MangaGamer、HIKARI FIELD 商城、STOVE、OOParts | `FANZA`、`JAST USA`、`MangaGamer`、`HIKARI FIELD 商城`、`STOVE`、`OOParts`。 |
| HIKARI FIELD 特设站、FANZA GAMES 独立官网 | `中文官网`、`官方网站`。 |
| 其他官网 | 明确指向 trial / download / dl / patch 路径或 `#trial` 时为 `体验版 / 补丁`，其余为 `官方网站`。 |

### 6.4 媒体择优与稳定顺序

媒体候选（`media_candidates`）仅收录合法安全 URL，并在所有候选入口排除 NextMoe 原始媒体中 `source: "censored"` 的预模糊打码衍生图，统一保留清晰原图与真实分级。封面从 NextMoe `cover` 与全部 `covers` 去重汇总后优先选择竖图；存在宽度至少 400 的竖图时排除更小缩略图，宽度至少 600 的置顶竖图优先，其余按像素面积降序。没有带尺寸竖图时依次回退 NextMoe `cover`、VNDB `image`、Bangumi 大图；与封面 URL 不同的 `cover_sfw` 单独保留。

横幅优先采用与封面 URL 不同、宽度至少 640 的 NextMoe 横版 `banner`；否则从 `banner`、`covers` 与 `screenshots` 中的其他横图择优。存在宽度至少 640 的候选时排除低清图，在宽度至少 1280 或最高像素档位内优先安全等级 `safe > suggestive > explicit`，再按面积降序；全部候选宽度不足 640 时取最大面积横图。横幅始终与封面使用不同 URL。

导出顺序固定为 `cover` → `cover_sfw` → `banner` → `screenshot`；同类按像素面积降序，面积相同保留上游原始顺序，最后以 URL 排序兜底。该顺序同时保证重复导出的字节确定性和高分辨率候选优先。

### 6.5 频道与验证边界

当前 JSONL v1.0 记录不含行级 `channel` 字段，新建作品频道由 `cmd/importer --default-channel` 按批次指定；RPG 等作品的行级频道自动分流留待后续扩展导出契约支持。

`scripts/staging/test-pipeline-e2e.mjs --rules-only` 使用离线夹具验证归一化边界；指定样本的实库回归通过只读快照与回滚事务验证门禁、确定性导出及四表指纹恢复，导出文件写入独立临时目录并在结束后清理。`scripts/staging/test-units-idempotency.mjs` 从暂存单元读取输入快照，在回滚事务内隔离审核与缓存夹具，核对重排、局部快照、失活与挂载隔离后四表指纹保持不变。
