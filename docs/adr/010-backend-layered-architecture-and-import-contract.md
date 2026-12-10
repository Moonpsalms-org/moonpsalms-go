# ADR-010：确定 MVP 后端 Go 分层架构与离线导入落地契约

## 状态

已接受。

已落地的切片为在线健康检查、数据库导入与统一迁移；业务 API、发布守卫、`media`、`auth`、`metadata`、`objstore`、`create-admin`、媒体同步和自动发布为后续规划。

## 背景

[ADR-007](./007-use-go-gin-for-backend-api.md) 与 [ADR-009](./009-use-sqlc-pgx-for-data-access.md) 确定后端采用 Go + Gin + sqlc + pgx；本决策规定目录与包边界、迁移入口、动态筛选方式，以及暂存库版本化 JSONL（`schema_version = "1.0"`）的入库契约。

结合真实样本导出数据，持久化契约需要覆盖以下情况：
1. OpenList 多卷压缩分流在导出 JSONL 中没有单一 `path`（`path` 为 `null`，分卷列表在 `files[]` 中），必须使用 `(provider, source_key)` 作为导入幂等键。
2. 单部作品在 `external_refs` 下会挂载同一数据源的多条发行级引用（如多个 VNDB `rID`），唯一约束不能简化为 `(entity_type, entity_id, source)`。
3. 导出数据提供外部 `media_candidates[]` 候选链接，后续媒体转存需将其保存到对象存储；当前纯数据库导入保留草稿状态。

## 决定

MVP 后端采用单一 Go module 下的模块化单体分层架构，遵守以下约束：

1. **双入口与单向四层依赖**：
   - 入口分为 `cmd/server`（已实现 `serve` / `migrate`，规划 `create-admin`）和 `cmd/importer`（离线 JSONL 幂等入库），`cmd/server` 不引用 `internal/importer`。
   - 依赖严格单向：`httpapi` / `importer` → 业务层（`works`、`media`、`auth`、`metadata`）→ `store` / `objstore`。所有依赖在 `cmd/*/main.go` 显式组装，不引入 DI 框架，不为单一实现预先定义接口。
   - `*gin.Context` 不得越过 `httpapi`；所有主库写入必须经过业务层。
2. **核心包与数据层工程选型**：
   - 核心业务包命名为 `works`，已实现导入编排、字段锁检查、派生规则和领域值类型；`work.go`、`release.go`、`mirror.go`、`publish.go`、`guard.go` 随后台接口后续落地。配置和 slog 初始化集中在 `config.LoadBase`、`LoadServer`、`NewLogger`，不设置独立日志包。
   - 数据库迁移统一通过 `store.Migrate(ctx, pool)`，使用 `stdlib.OpenDBFromPool` 复用池配置，由 goose 执行嵌入的 `db/migrations/`；生产 `server migrate` 与临时 schema 集成测试使用同一入口。规划中的列表筛选使用 `sqlc.narg()` 与固定排序；跨表事务统一经 `store.WithTx`（`pgx.BeginFunc` + `Queries.WithTx`）控制。
   - 后续 `internal/metadata` 仅实现供后台按指定外部 ID 拉取单条详情的轻量客户端，不在 Go 侧重复实现 Node.js 离线暂存管道的批量搜索与缓存框架。
   - JSONL 顶层 DTO 保持独立，复用 `works` 中的 `LocalizedText`、`Company`、`ImportLink`、`ImportRef`，在业务入库边界统一编码 JSONB；跨语言哈希金样使用版本化 `internal/importer/testdata/golden_v1.jsonl`，不依赖本地 `data/` 文件。
3. **主库幂等键与业务保护边界**：
   - `download_mirrors` 使用部分唯一索引 `(provider, source_key) WHERE source_key IS NOT NULL` 作为导入幂等键，`url`（手工单链）与 `files jsonb`（文件清单，含单文件与多卷导入）严格互斥，并增加 `locked_fields`（锁键 `'endpoints'`）保护人工换链；`resource_releases.release_key` 改为全局部分唯一，防止跨作品纠偏导致归属分裂。
   - `external_source_refs` 使用 `(entity_type, entity_id, source, external_entity_kind, external_id)` 作为行级唯一键，并以部分唯一索引 `(source, external_id) WHERE entity_type = 'work' AND external_entity_kind = 'work'` 防止跨作品外部身份冲突；不引入数据库触发器，由业务层在统一 `works` 行锁事务内校验目标存在并清理硬删草稿关联引用。
   - 导入先在事务内 `FOR UPDATE` 锁住作品与发布项，再由 Go 求出最终列值：先确定生效语言，归一化本地化类型与渠道／平台，再应用源列锁，依据生效源列推导分组、标题和修正状态，最后应用派生列锁。更新 SQL 用 `IS DISTINCT FROM` 判断实际变化并保留 JSONB 语义相等；仅哈希变化时单独推进 `last_import_hash`，不刷新 `updated_at`，结果为 `unchanged`。后续后台三态 `PATCH` 只锁定实际改变的字段，并使用同一作品事务边界。
   - `media_assets.work_id` 为 `NOT NULL REFERENCES works(id) ON DELETE CASCADE`；封面复合外键 `(id, cover_media_id) -> media_assets(work_id, id) ON DELETE RESTRICT` 保证同作品归属。媒体以 `deleted_at` 表达软删，`(work_id, source_url) WHERE source_url IS NOT NULL` 的唯一索引覆盖墓碑，防止重复抓取。
   - 后续草稿硬删先锁作品并确认未曾公开，暂存对象键、置空 `cover_media_id`、清理关联外部引用，再删除作品并级联删行；提交后 best-effort 删除对象，失败记录对象键供人工清理。媒体行不脱离作品保留，MVP 不设置独立的媒体生命周期状态机。
   - 后续已公开作品守卫统一先锁 `works` 行，覆盖 Mirror 停用／失效／删除、Release 下架／转草稿／删除和封面解绑／删图路径。
4. **离线导入媒体转存与发布策略（后续规划）**：
   - 当前 `--sync-media` 默认关闭，开启会明确报错。后续通过 `media.Service` 与对象存储客户端将封面和截图转存至 S3/B2，先上传对象，再在作品行锁事务内复核归属、去重并写媒体行；写库失败时 best-effort 删除本次上传对象。相同 URL 按角色优先级与安全等级归并，墓碑仍阻止重新抓取；单图失败不回滚已完成的作品导入。
   - 当前导入默认落 `draft`，重跑跳过墓碑且不改公开状态。后续 `--auto-publish` 仅公开满足校验的草稿，不重新公开管理员已 `taken_down` 的作品或资源。

## 影响

- **收益**：导入写入和未来后台编辑共用业务边界；迁移与集成测试使用同一 goose 入口，字段锁及派生列求值集中在事务内，数据库负责最终差异与约束检测。
- **代价**：后续媒体转存需要对象存储凭据与出站权限，上传和数据库写入之间的进程退出、以及删除对象失败可能留下无引用对象，MVP 由日志与人工清理处理；后台接口需按 `PATCH` 语义维护请求 DTO，避免误锁未修改字段。
- **待协同事项**：前后端接口契约同步方式（OpenAPI 生成或 Go 导出 TS 类型）在前端工程方案定稿时一并确定。

## 参考

- [MVP 施工规范](../roadmap/mvp-scope.md)
- [后端架构现状](../architecture.md)
- 待实现后端切片规格（全部后端切片已落地并入[后端架构现状](../architecture.md)，原规划页已按治理规则移除）
- [离线导入暂存管道](../staging-pipeline.md)
- [ADR-007：使用 Go 和 Gin 构建后端 API](./007-use-go-gin-for-backend-api.md)
- [ADR-009：使用 sqlc 和 pgx 作为 Go 数据访问层](./009-use-sqlc-pgx-for-data-access.md)
