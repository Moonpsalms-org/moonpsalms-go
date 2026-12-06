# ADR-010：确定 MVP 后端 Go 分层架构与离线导入落地契约

## 状态

已接受。

## 背景

[ADR-007](./007-use-go-gin-for-backend-api.md) 与 [ADR-009](./009-use-sqlc-pgx-for-data-access.md) 已确定后端采用 Go + Gin + sqlc + pgx，但具体目录布局、分包边界、数据库迁移与动态筛选方式，以及 Go 入库工具如何对接暂存库导出的版本化 JSONL（`schema_version = "1.0"`）尚未定案。

此外，结合已产出的 28 部真实样本导出数据，建表前必须消除三类落地隐患：
1. OpenList 多卷压缩分流在导出 JSONL 中没有单一 `path`（`path` 为 `null`，分卷列表在 `files[]` 中），必须使用 `(provider, source_key)` 作为导入幂等键。
2. 单部作品在 `external_refs` 下会挂载同一数据源的多条发行级引用（如多个 VNDB `rID`），唯一约束不能简化为 `(entity_type, entity_id, source)`。
3. 导出数据提供的是外部 `media_candidates[]` 候选链接，若 `cmd/importer` 不负责转存至对象存储，样本作品将因缺少 `media_assets` 封面而无法通过发布校验。

## 决定

MVP 后端采用单一 Go module 下的模块化单体分层架构，遵守以下约束：

1. **双入口与单向四层依赖**：
   - 入口分为 `cmd/server`（`serve` / `migrate` / `create-admin`）和 `cmd/importer`（离线 JSONL 幂等入库），`cmd/server` 不引用 `internal/importer`。
   - 依赖严格单向：`httpapi` / `importer` → 业务层（`works`、`media`、`auth`、`metadata`）→ `store` / `objstore`。所有依赖在 `cmd/*/main.go` 显式组装，不引入 DI 框架，不为单一实现预先定义接口。
   - `*gin.Context` 不得越过 `httpapi`；所有主库写入必须经过业务层。
2. **核心包与数据层工程选型**：
   - 核心业务包命名为 `works`（异步任务统一使用 `job`/`task`/`workflow` 词根，避免命名冲突），内部按实体与职责拆分为 `work.go`、`release.go`、`mirror.go`、`publish.go`、`guard.go`、`lock.go`、`import.go`、`service.go`、`errors.go`。
   - 数据库迁移使用 `goose`（SQL 位于 `db/migrations/` 并嵌入 `server` 二进制，由 `server migrate` 显式执行）；动态列表筛选使用 `sqlc.narg()`，固定排序，不引入查询构建库；跨表事务统一经 `store.WithTx`（`pgx.BeginFunc` + `Queries.WithTx`）控制。
   - `internal/metadata` 在 MVP 仅实现供后台按指定外部 ID 拉取单条详情的轻量客户端，不在 Go 侧重复实现 Node.js 离线暂存管道的批量搜索与缓存框架。
3. **主库幂等键与业务保护边界**：
   - `download_mirrors` 使用部分唯一索引 `(provider, source_key) WHERE source_key IS NOT NULL` 作为导入幂等键，`url`（手工单链）与 `files jsonb`（文件清单，含单文件与多卷导入）严格互斥，并增加 `locked_fields`（锁键 `'endpoints'`）保护人工换链；`resource_releases.release_key` 改为全局部分唯一，防止跨作品纠偏导致归属分裂。
   - `external_source_refs` 使用 `(entity_type, entity_id, source, external_entity_kind, external_id)` 作为行级唯一键，并以部分唯一索引 `(source, external_id) WHERE entity_type = 'work' AND external_entity_kind = 'work'` 防止跨作品外部身份冲突；不引入数据库触发器，由业务层在统一 `works` 行锁事务内校验目标存在并清理硬删草稿关联引用。
   - 后台更新作品、资源发布项与分流采用语义化三态 `PATCH`（区分未传 / 显式 `null` / 有值），仅将实际发生变更的字段名加入 `locked_fields text[]`，导入 upsert 按列检查 `locked_fields` 避免覆写人工编辑。
   - `works.cover_media_id` 通过复合外键 `(id, cover_media_id) -> media_assets(work_id, id) ON DELETE RESTRICT` 保证封面同作品归属；`media_assets` 取消随作品级联删除以保留对象存储清理账本；已公开作品守卫统一先锁 `works` 行，覆盖 Mirror 停用/失效/删除、Release 下架/转草稿/删除以及封面解绑/删图全部写路径。
4. **离线导入媒体转存与发布策略**：
   - `cmd/importer` 注入 `media.Service` 与对象存储客户端，默认开启 `--sync-media` 将封面与定量截图候选转存至 S3/B2，同 URL 多用途候选按 `cover > banner > screenshot` 去重并取更严格安全等级，按包含软删墓碑的 `(work_id, source_url)` 幂等写入 `media_assets`；单图失败仅告警不回滚作品入库。
   - 软删墓碑在普通重跑导入中一律跳过并报告，不隐式复活；导入默认落 `draft`，显式传入 `--auto-publish` 时仅对处于 `draft` 且满足发布校验的作品自动公开，绝不重新公开已被管理员下架（`taken_down`）的作品或资源。

## 影响

- **收益**：分层清晰且无冗余抽象，在线后台与离线导入共用同一套业务不变量与事务边界；主表 DDL 与真实导出样本完全对齐，可直接进入首版 SQL 迁移与 `sqlc` 代码生成阶段。
- **代价**：`cmd/importer` 运行媒体同步时需要对象存储凭据与网络出站权限（可通过 `--sync-media=false` 在纯本地数据库测试时关闭）；后台接口需要严格按 `PATCH` 语义维护请求 DTO，避免误锁未修改字段。
- **待协同事项**：前后端接口契约同步方式（OpenAPI 生成或 Go 导出 TS 类型）在前端工程方案定稿时一并确定。

## 参考

- [MVP 施工规范](../product/MVP_SCOPE.md)
- [后端代码架构（MVP 定稿）](../drafts/BACKEND_ARCHITECTURE.md)
- [离线导入暂存库设计](../drafts/STAGING_DATABASE.md)
- [ADR-007：使用 Go 和 Gin 构建后端 API](./007-use-go-gin-for-backend-api.md)
- [ADR-009：使用 sqlc 和 pgx 作为 Go 数据访问层](./009-use-sqlc-pgx-for-data-access.md)
