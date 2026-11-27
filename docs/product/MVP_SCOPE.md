# MVP 施工规范

> **本文件是 MVP 阶段的唯一施工依据。**
> `PRD.md`、`docs/design/*` 和 `docs/planning/*` 保留作远期参考，冲突时以本文件为准。写 MVP 时只需守住这里的范围和 **5 条护栏**，不需要反复回翻远期文档。

## 1. MVP 目标与前提

先用小规模数据跑通「**导入 → 展示 → 后台维护**」的最小闭环：

- **只跑示例数据**：MVP 先处理 **20~50 条**有代表性的样本数据验证全流程，跑顺后再做全量迁移。
- **不考虑空游戏条目**：本站是资源站，每部作品都由实际资源驱动，公开作品必须至少有 1 条可用下载分流。
- **先只迁 B2**：MVP 自动迁移只处理 **B2** 分流；Hexo 旧站里的 PikPak、123 云盘暂缓到 MVP 之后补迁（表结构里直接预留好 `provider` 字段即可）。

## 2. MVP 要做什么

### 2.1 离线导入工具（独立 CLI：`cmd/importer`）

所有抓取、清洗、匹配和入库全部放在独立 CLI 里，不塞进 Web 服务：

1. **拉取 OpenList 清单**：通过 OpenList API 或 WebDAV + `rclone lsjson`（开工前实测二选一）导出本地清单快照，后续步骤全部离线消费快照，方便反复重跑。
2. **文件名分类与配对**：按规则把文件归类（本体 / 补丁 / DLC / 附属资料 / 忽略项），提取干净的游戏名和基础版本/语言信息，方便把同一游戏的文件聚合起来去匹配外部条目。
3. **聚合元数据**：调用 **VNDB、Bangumi、NextMoe** 的 HTTP API，同时直接解析 **Hexo 旧站项目源码**（Markdown / Frontmatter）；各数据源做本地缓存和限流，按固定优先级合并，不乱覆盖。
   - *注：`hibikari` 作为潜在补充源先记为待调研，不阻塞 MVP。*
4. **中间清单审核（人工 + LLM 协作）**：聚合后先输出可读的 JSON/JSONL 中间清单，**不直接写库**。规则高置信度命中的直接过；命名模糊、匹配不准或有冲突的条目，可交给**高性价比 LLM 协作初筛和消歧**，最后人工抽查/确认。
5. **幂等入库**：按事务把作品、`ResourceRelease`、`DownloadMirror`（B2）和外部 ID 映射写入 PostgreSQL。重复跑导入只做安全更新，**绝不覆盖后台人工改过的字段**。

### 2.2 前台展示

- **列表页**：首页最新更新、基础分类/频道切换、分页、标题与别名关键词搜索。
- **详情页**：展示封面、基础信息、简介、图库（如有）以及按资源发布项分组的多链接下载区（显示平台、提取码、解压密码、备注和可用状态）。
  - *缺字段处理*：外部数据源质量不稳定，前台只强依赖“标题、封面、分类、分级、下载区”，发行日/制作方/图库等可选字段缺失时直接隐藏区块，不要留空白占位。
- **NSFW 基础处理**：`Work` 默认 `sfw`；标记为 `nsfw` 的页面输出 `noindex`，前台提供基础遮罩或提示。

### 2.3 极简后台（`/admin`）

- **登录**：单站长账号登录。
- **作品维护**：新建、编辑、绑定封面/图库、切换 `draft / published / taken_down`。人工改过的字段受保护，不被导入覆盖。
- **资源与分流维护**：独立增删改查 `ResourceRelease`（排序、切换发布状态 `draft / published / taken_down`）和 `DownloadMirror`（排序、切换可用状态 `active / broken / disabled`，默认支持 B2 及手工填外部链接）。
- **外部元数据辅助填充**：输入 VNDB / Bangumi / NextMoe ID 拉取信息填充空白字段，已有人工内容默认不覆盖。
- **发布与防误删校验**：作品从草稿发布时，必须有基础信息、封面、至少 1 个已发布资源和 1 条 `active` 分流；修改或禁用已公开作品的最后一条可用分流时，服务端拦截，要求先补分流或下架作品。

## 3. MVP 明确不做（留到上线后）

- **全量迁移与旧网盘补迁**：全量 OpenList 清洗、Hexo 里的 PikPak / 123 批量迁移，以及其他历史网盘（百度、夸克、OneDrive、Google Drive、MEGA 等）。
- **空百科条目**：没有可下载资源的占位条目。
- **虚拟文件系统**：`ResourceFileSet / ResourceFile`、后台虚拟目录、私有 WebDAV（后期 1 行外键迁移即可接上）。
- **重度媒体与运维**：S3 分片直传、媒体自动清理 GC 与对账、自动死链检测、批量换链工具。
- **重交互与扩展功能**：前台详情页内联管理入口、`Work + Release` 双实体搜索、独立搜索引擎、标签/别名治理、Wiki 版本控制、用户注册/投稿/评论/评分/收藏。
- **额外中间件**：Redis、消息队列。

## 4. 5 条架构护栏（开发时必须守住）

不需要为未来功能提前写复杂抽象，只要守住下面 5 条，远期蓝图全都是增量加法：

1. **三层实体分表**：`works`、`resource_releases`、`download_mirrors` 独立建表，下载链接绝不塞进正文或 JSON；`download_mirrors` 用通用 `provider` 字段区分来源。
2. **状态维度拆开**：发布状态（`publication_state`，用于 `Work` / `ResourceRelease`）、分流可用状态（`availability_state`，用于 `DownloadMirror`）、内容分级（`content_rating`）和软删除（`deleted_at`）各自独立，由数据库约束保底。
3. **外部 ID 单独成表**：用 `external_source_refs (entity_type, entity_id, source, external_id)` 存所有外部映射，以后加 `hibikari` 或 Steam/DLsite 零改表；并区分人工编辑与自动导入来源。
4. **主键稳定、媒体解耦**：表关联用不可变 ID，URL 用可改的 `slug`；封面和图库统一引用 `media_assets`，不在业务表硬编码裸外链。
5. **守住两道代码墙**：
   - Web 层：`handler`（Gin）只管 HTTP，不写业务；`service` 不碰 `gin.Context`；`store` 只管数据库。
   - 离线层：OpenList 采集、文件名分类、多源聚合与 LLM 审核全在独立 CLI，不污染在线 Web 服务。

## 5. 已冻结技术栈与基本工程要求

| 层级 | 选型 | 说明 |
| :--- | :--- | :--- |
| 后端 | **Go + Gin** | [ADR-007](../adr/007-use-go-gin-for-backend-api.md) |
| 数据访问 | **sqlc + pgx（动态筛选按需用 squirrel）** | 固定查询与导入用 `sqlc`，动态列表筛选共用同一个 `pgx` 连接池走 `squirrel`；[ADR-009](../adr/009-use-sqlc-pgx-for-data-access.md) |
| 数据库 | **PostgreSQL** | 唯一主库，MVP 搜索直接走 PG |
| 前端 | **Next.js (App Router) + React + TypeScript** | 搭配 **Tailwind CSS + shadcn/ui**，前台 SSR，后台 CSR；[ADR-008](../adr/008-use-nextjs-react-for-frontend.md) |
| 对象存储 | **S3 兼容（优先 B2）** | 托管必要媒体与 MVP 资源分流 |
| 部署 | **Docker Compose** | Go API + Next.js + PostgreSQL + HTTPS 反向代理 |
| 暂不引入 | **Redis / 消息队列 / 独立搜索引擎** | 等真实遇到性能或异步重试痛点再加 |

**顺手守住 3 条工程底线**（不花大时间，但能省掉大麻烦）：
- 表结构一律用版本化 SQL 迁移管理，关键外键和状态合法值下沉到 PostgreSQL 约束。
- 只测最容易出 Bug 的地方：文件名分类单测（用真实样本）、元数据合并规则单测、幂等入库和最后一条分流拦截的集成测试。
- 管理员密码用 Argon2id/bcrypt，密钥走环境变量，服务带 `/healthz`，生产库做好数据卷持久化与定时 `pg_dump` 备份。

## 6. 上线验收标准与范围纪律

### 验收标准

- [ ] 用 `cmd/importer` 跑通 20~50 条样本：OpenList 扫描分类 → 多源聚合（VNDB / Bangumi / NextMoe + Hexo 源码）→ 中间清单审核（人工 / 可选 LLM）→ B2 分流幂等入库。
- [ ] 前台能正常浏览列表、搜索、查看详情与下载链接，缺字段时不破版，NSFW 页面带 `noindex` 和基础遮罩。
- [ ] 管理员能登录 `/admin` 维护作品、资源与分流，并触发发布校验与最后一条分流拦截。
- [ ] Docker Compose 公网部署可访问（HTTPS + 数据库持久化与备份）。

### 范围纪律

开发中冒出新想法时直接二选一：
- 没它就跑不通“样本导入 / 前台下载 / 后台维护” → **做**。
- 属于全量迁移、PikPak/123 补迁、体验优化或远期功能 → **记入根目录 `TODOs.md` 的 `Icebox`，继续手头切片**。
