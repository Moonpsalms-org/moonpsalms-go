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
```

- 同源代理：`/api` 由反向代理转发给 Go 服务，前后台与 API 同源，后台会话使用 `HttpOnly` Cookie，不引入 CORS。
- 计划新增包与职责边界（均遵守 `httpapi`/`importer` → 业务层 → `store`/`objstore` 单向依赖）：

| 待建包 / 文件 | 目标职责 | 边界禁令 |
| :--- | :--- | :--- |
| `internal/works` | 作品发布校验与下架 | 不引用 `gin`、`net/http` 或 CLI 参数 |
| `internal/metadata` | 后台按指定 VNDB / Bangumi / NextMoe ID 拉取单条详情辅助填充空白字段 | 不写数据库；不重复实现离线批量搜索与 API 缓存 |

## 2. `works.Service` 待建业务契约

### 2.1 待建作品状态操作

- `PublishWork`：在父作品锁内执行下列发布校验，成功后公开作品。
- `TakeDownWork`：在父作品锁内将作品置为 `taken_down`，保留首次公开时间和子项状态。

### 2.2 发布校验（`PublishWork`）

在单事务内先对目标 `works` 行执行 `SELECT ... WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`，校验全部前提：
1. `title` 非空，`channel` 与 `content_rating` 合法。
2. `cover_media_id IS NOT NULL`，且对应 `media_assets` 行存在、未软删、归属该作品。
3. 至少存在 1 条 `deleted_at IS NULL` 且 `publication_state = 'published'` 的资源发布项，且其下至少有 1 条 `deleted_at IS NULL` 且 `availability_state = 'active'` 的下载分流。

任一条件不满足时回滚并返回 `ErrPublishRequirementsNotMet`（附结构化 `missing[]` 清单）；通过则置 `publication_state = 'published'` 并写入 `published_at = COALESCE(published_at, NOW())`。

## 3. 待建 HTTP API

已落地的健康检查、公开查询、会话、后台管理与错误映射见[后端架构现状](../architecture.md)。

| 路径 | 用途 | 鉴权 |
| :--- | :--- | :--- |
| `POST /api/admin/works/:id/publish`、`POST /api/admin/works/:id/takedown` | 发布校验并公开、下架 | 管理员会话 |
| `POST /api/admin/works/:id/metadata-fill` | 按外部 ID 拉取单条元数据建议或填充空白字段 | 管理员会话 |

## 4. 自动发布（`--auto-publish`）规格

仅对当前处于 `draft` 的作品尝试将有 `active` 分流的草稿发布项置为 `published` 并调用 `PublishWork`，校验未过则保留 `draft` 并在报告列出缺失项；绝不自动重新公开管理员已 `taken_down` 的作品或发布项。

## 5. 待协同项与远期扩展预留（Post-MVP）

- **前端类型同步**：在 `web/` 前端工程初始化时基于 `api/openapi.yaml` 确定 TypeScript 类型生成流程。
- **Post-MVP 接入点**（当前严禁提前引入）：Redis 缓存（`internal/cache`）、基于 PostgreSQL 的异步任务队列（`cmd/jobrunner` + `internal/jobs`，遵守禁用 `work*` 词根约定）、独立搜索引擎（`internal/search`）、站内对象存储文件包（`ResourceFileSet` / `ResourceFile`）。
