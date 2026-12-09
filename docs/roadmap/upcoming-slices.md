# 待实现后端切片规格

> 本文档汇总 MVP 范围内（见 [MVP 施工规范](./mvp-scope.md)）**尚未编码落地**的后端模块、业务方法与 HTTP 接口规格。
> 已落地的代码结构与导入契约见[后端架构现状](../architecture.md)。每当下列某个切片编码合并后，应将其实际落地结构迁入 `architecture.md` 并从本文移除对应待建章节。

## 1. 目标系统拓扑与待增模块

```mermaid
flowchart LR
    Browser["浏览器"] --> Proxy["HTTPS 反向代理"]
    Proxy -->|"/ 与 /admin"| Next["Next.js"]
    Proxy -->|"/api"| Server["cmd/server (Go + Gin)"]
    Next -->|"SSR 取数"| Server
    Server --> PG[("PostgreSQL 主库")]
    Server --> B2[("B2 / S3")]
    Server -->|"后台按 ID 辅助填充"| ExtAPI["VNDB / Bangumi / NextMoe"]

    subgraph Offline["离线导入（本地运行，不部署）"]
        Stage["Node.js scripts/staging"] --> Staging[("moonpsalms_staging")]
        Stage --> JSONL["JSONL v1.0"]
        JSONL --> Importer["cmd/importer (Go)"]
    end
    Importer --> PG
    Importer -->|"--sync-media 转存候选图"| B2
```

- 同源代理：`/api` 由反向代理转发给 Go 服务，前后台与 API 同源，后台会话使用 `HttpOnly` Cookie，不引入 CORS。
- 计划新增包与职责边界（均遵守 `httpapi`/`importer` → 业务层 → `store`/`objstore` 单向依赖）：

| 待建包 / 文件 | 目标职责 | 边界禁令 |
| :--- | :--- | :--- |
| `internal/works`（`work.go` / `release.go` / `mirror.go` / `publish.go` / `guard.go`） | 前台查询检索；后台三态 `PATCH` 编辑与字段加锁/解锁；草稿硬删与曾公开作品软删；发布校验与最后可用分流守卫 | 不引用 `gin`、`net/http` 或 CLI 参数 |
| `internal/auth` + `db/queries/auth.sql` + `server create-admin` | 单站长账号初始化、Argon2id 密码哈希、PostgreSQL 会话创建/校验/销毁 | Cookie 读写留在 `httpapi` |
| `internal/media` + `internal/objstore` + `db/queries/media.sql` | S3/B2 兼容客户端；后台图片上传；供 `importer` 按 `source_url` 幂等转存候选图 | 不处理游戏下载分流文件；不引入独立媒体 GC 状态机 |
| `internal/metadata` | 后台按指定 VNDB / Bangumi / NextMoe ID 拉取单条详情辅助填充空白字段 | 不写数据库；不重复实现离线批量搜索与 API 缓存 |

## 2. `works.Service` 待建业务契约

### 2.1 方法规划与删除策略

- **作品**：`ListWorks`、`GetWorkBySlug`、`CreateWork`、`UpdateWork`（三态 `PATCH`：区分未传 / 显式 `null` / 有值，仅将实际变更的导入覆盖列并入 `locked_fields`，并预留单字段解锁能力）、`PublishWork`、`TakeDownWork`、`DeleteWork`。
  - **删除策略**：曾公开作品（`published_at IS NOT NULL`）仅允许软删；从未公开的草稿（`published_at IS NULL`）允许硬删。
  - **草稿硬删事务顺序**：锁 `works` 行并确认 `published_at IS NULL` → 读取暂存所属 `media_assets` 的 `storage_key` → 置 `works.cover_media_id = NULL` → 删除该作品及其所属发布项的 `external_source_refs` → 删除 `works`（外键级联删除 `media_assets`、`resource_releases`、`download_mirrors`）；事务提交后 best-effort 删除对象存储文件，失败记录对象键日志供人工清理。
- **资源发布项**：`CreateRelease`、`UpdateRelease`、`ReorderReleases`、`DeleteRelease`（硬删未公开草稿发布项前须先锁所属 `works` 行并清理其 `external_source_refs`）。
- **下载分流**：`CreateMirror`、`UpdateMirror`、`ReorderMirrors`、`DeleteMirror`（`url` 与 `files` 共用 `'endpoints'` 锁键）。
- **动态列表筛选**：使用 `sqlc.narg()` 处理可选筛选参数（`channel`、`content_rating`、关键词匹配 `title` 与 `aliases`），固定排序 `updated_at DESC, id DESC`，不引入查询构建库。

### 2.2 发布校验（`PublishWork`）

在单事务内先对目标 `works` 行执行 `SELECT ... WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`，校验全部前提：
1. `title` 非空，`channel` 与 `content_rating` 合法。
2. `cover_media_id IS NOT NULL`，且对应 `media_assets` 行存在、未软删、归属该作品。
3. 至少存在 1 条 `deleted_at IS NULL` 且 `publication_state = 'published'` 的资源发布项，且其下至少有 1 条 `deleted_at IS NULL` 且 `availability_state = 'active'` 的下载分流。

任一条件不满足时回滚并返回 `ErrPublishRequirementsNotMet`（附结构化 `missing[]` 清单）；通过则置 `publication_state = 'published'` 并写入 `published_at = COALESCE(published_at, NOW())`。

### 2.3 已公开作品完整性与最后可用分流守卫

所有在线写操作、导入与媒体维护统一遵守加锁顺序：**先锁 `works` 行（`FOR UPDATE`），再操作子表**（跨作品批量操作按 `works.id` 升序加锁）。

| 触发操作 | 拦截条件（针对 `works.publication_state = 'published'` 且未软删） | 返回错误与 HTTP 映射 |
| :--- | :--- | :--- |
| `UpdateMirror`（改为 `broken` / `disabled`）、`DeleteMirror` | 执行后该作品可用发布项下的 `active` 分流总数变为 0 | `ErrLastActiveMirror` → `409` |
| `UpdateRelease`（改为 `draft` / `taken_down`）、`DeleteRelease` | 执行后该作品不再存在满足发布前提的可用发布项 | `ErrLastActiveMirror` → `409` |
| `UpdateWork`（清空必填项或改绑无效封面） | 破坏已公开作品必填基础信息或封面约束 | `ErrPublishRequirementsNotMet` → `422` |
| `DeleteMedia`（软删或硬删媒体） | 目标媒体正被已公开作品的 `cover_media_id` 引用 | `ErrPublishRequirementsNotMet` → `422` |

拦截时拒绝变更，要求管理员先补充替代分流/资源或显式调用 `TakeDownWork` 下架作品，绝不静默将公开作品降回草稿。

## 3. HTTP API 路由与错误映射规格

### 3.1 待建端点清单（`GET /healthz` 已落地）

| 路径 | 用途 | 鉴权 |
| :--- | :--- | :--- |
| `GET /api/v1/works` | 前台作品列表：分页、频道筛选、关键词搜索（仅 `published` 且未软删） | 公开 |
| `GET /api/v1/works/:slug` | 前台作品详情：基础信息、媒体（含 `safety_level`）、按 `display_group` 分组的可用资源与分流、官方链接、`content_rating` | 公开 |
| `POST /api/admin/session`、`DELETE /api/admin/session` | 站长登录（签发 `HttpOnly`/`SameSite=Lax` Cookie）、登出 | 公开 / 会话 |
| `GET/POST /api/admin/works`、`GET/PATCH/DELETE /api/admin/works/:id` | 后台作品列表、创建草稿、三态 `PATCH` 更新、删除 | 管理员会话 |
| `POST /api/admin/works/:id/publish`、`POST /api/admin/works/:id/takedown` | 发布校验并公开、下架 | 管理员会话 |
| `POST /api/admin/works/:id/metadata-fill` | 按外部 ID 拉取单条元数据建议或填充空白字段 | 管理员会话 |
| `POST /api/admin/works/:id/releases`、`PATCH/DELETE /api/admin/releases/:id`、`PUT /api/admin/works/:id/releases/order` | 资源发布项 CRUD、状态切换与排序 | 管理员会话 |
| `POST /api/admin/releases/:id/mirrors`、`PATCH/DELETE /api/admin/mirrors/:id`、`PUT /api/admin/releases/:id/mirrors/order` | 下载分流 CRUD、可用状态切换与排序 | 管理员会话 |
| `POST /api/admin/works/:id/media`、`PATCH/DELETE /api/admin/media/:id` | 媒体上传至对象存储、绑定封面、调整 `safety_level` 与排序 | 管理员会话 |

- **实时会话校验**：`/api/admin/*` 中间件每次联查 `sessions` 与 `users`，同时校验 `sessions.expires_at > NOW()`、`users.is_active = TRUE` 且 `users.role = 'admin'`。

### 3.2 集中错误映射（`httpapi/errors.go`）

已落地的 `works.ErrConflict`、参数与 JSON 解码错误及未分类错误映射见[HTTP 契约与错误边界](../architecture.md#http-契约与错误边界)。下列映射在对应业务包与错误落地时接入：

| 业务错误 | HTTP 状态码 | 响应要点 |
| :--- | :--- | :--- |
| `works.ErrNotFound` / `media.ErrNotFound` | `404` | 统一错误码 `not_found` |
| `works.ErrLastActiveMirror` | `409` | 错误码 `last_active_mirror` |
| `works.ErrPublishRequirementsNotMet` | `422` | 返回 `missing[]` 缺失项清单 |
| `auth.ErrUnauthenticated` | `401` | 清除失效 Cookie |
| `auth.ErrForbidden` | `403` | 已登录但角色非 `admin` |

## 4. 媒体转存（`--sync-media`）与自动发布（`--auto-publish`）规格

1. **同 URL 多用途去重与配额**：同一 `source_url` 按 `cover > banner > screenshot` 决定唯一 `role`（`cover_sfw` 不覆盖主 `cover`），再计算 `--max-screenshots`（默认 `8`）配额；安全等级取更严格值。按包含软删墓碑的 `(work_id, source_url)` 查重跳过。
2. **先上传对象再写库**：先下载解码图片取得尺寸、类型与 SHA-256，上传至唯一 `storage_key`，再在锁住 `works` 行的事务内复核作品未删、去重并插入 `media_assets`（若 `'cover_media_id'` 未锁定且为空则绑定封面）。写库失败或竞态重复时 best-effort 删除本次上传对象并记录日志。单图失败仅记入报告告警，不回滚作品入库事务。
3. **`--auto-publish`**：仅对当前处于 `draft` 的作品尝试将有 `active` 分流的草稿发布项置为 `published` 并调用 `PublishWork`，校验未过则保留 `draft` 并在报告列出缺失项；绝不自动重新公开管理员已 `taken_down` 的作品或发布项。

## 5. 待协同项与远期扩展预留（Post-MVP）

- **前端类型同步**：在 `web/` 前端工程初始化时基于 `api/openapi.yaml` 确定 TypeScript 类型生成流程。
- **Post-MVP 接入点**（当前严禁提前引入）：Redis 缓存（`internal/cache`）、基于 PostgreSQL 的异步任务队列（`cmd/jobrunner` + `internal/jobs`，遵守禁用 `work*` 词根约定）、独立搜索引擎（`internal/search`）、站内对象存储文件包（`ResourceFileSet` / `ResourceFile`）。
