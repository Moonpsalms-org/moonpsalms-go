# 技术栈 RFC

RFC 是 Request for Comments，即征求意见稿。本文档用于整理技术选型的讨论过程、评估维度、推荐结论和后续需要沉淀为 ADR 的决策。

本文档记录技术选型讨论、最终推荐方案和后续 ADR 拆分。当前主技术栈已经收敛，具体关键决策以 ADR 为准。

## 结论

推荐技术栈：

```text
后端：Go + Gin
数据访问：sqlc + pgx
数据库：PostgreSQL
前端：Next.js + React + TypeScript
渲染：前台 SSR，后台 CSR / 混合渲染
媒体：S3 兼容对象存储
缓存 / 队列：Redis 预留，MVP 不强依赖
搜索：MVP 先使用 PostgreSQL 基础搜索，后续再评估 Meilisearch / OpenSearch
部署：Docker Compose 起步
```

这个选择兼顾三件事：

- 项目长期需要：资源站前台、后台发布、资源维护、媒体上传和外部导入都需要稳定的工程边界。
- 个人学习目标：Go 后端、SQL、PostgreSQL、前端 SSR 和对象存储都值得掌握。
- 现实技术栈焦虑：Gin 更贴近国内常见 Go Web 栈，降低学习迁移成本。

## 已知偏好

- 后端偏好 Go。
- 数据库倾向 PostgreSQL。
- 缓存 / 队列倾向 Redis。
- 不想使用 Python、C 系、Rust、Java。

## 待评估方向

- Go 后端 + 前后端分离。已采用。
- TypeScript 全栈。暂不作为主线。
- Next.js / React 是否适合作为第一版前台。已采用。
- Vue / Nuxt 是否作为备选。保留为备选，不作为主线。
- 是否需要 SSR。前台需要 SSR，后台不强制。
- ORM / 数据访问层选择。已采用 sqlc + pgx，GORM 作为就业栈练习或备选。

## 评估维度

后续比较技术方案时，至少需要考虑：

- 个人开发效率。
- 长期维护成本。
- Agent 辅助开发效果。
- 类型安全。
- 数据迁移和 SQL 可控性。
- SEO 和前台性能。
- 后台管理开发效率。
- 对象存储、队列、搜索等基础设施集成。
- 部署复杂度。

## 主要取舍

### Go + Gin

Gin 资料多、生态成熟，包含路由、中间件、JSON binding、validation、recovery 等常见 Web 能力。它比 Chi 更贴近国内常见 Go Web 技术栈，适合把本项目同时作为学习项目和作品项目。

需要注意的是，业务逻辑不应直接依赖 `gin.Context`。推荐把代码分为 handler、service、repository / query 三层，handler 负责 HTTP，service 负责业务规则，query 负责数据访问。

### Next.js + React + TypeScript

资源站前台需要首页、频道页、详情页、SEO、Open Graph、NSFW noindex 和图片展示。Next.js / React 生态成熟，AI agent 生成质量和资料密度也更高。

后台可以放在同一个前端工程内，但不需要强 SSR。后台更关注表单效率、批量维护和状态反馈。

### sqlc + pgx

本项目的数据规则不只是简单 CRUD。发布校验、资源状态、分流可用性、批量替换、删除拦截和搜索筛选都需要清晰 SQL。sqlc 可以从 SQL 生成类型安全 Go 代码，pgx 是 PostgreSQL 场景下成熟的 Go 驱动。

GORM 更适合快速 CRUD 和国内就业栈熟悉度。为了补齐这部分经验，可以另做小型 Gin + GORM 练习项目，但主项目不以 GORM 作为默认数据访问层。

### PostgreSQL

PostgreSQL 作为主数据库，负责作品、资源、分流、媒体、外部来源引用、状态和基础搜索。Redis、独立搜索引擎和队列在 MVP 阶段不作为强依赖。

### S3 兼容对象存储

媒体不长期热链外站资源。图片上传和外部图片导入最终都应进入本站对象存储。具体服务商可以后续在对象存储专项中确定。

## Context7 要求

后续讨论具体库、框架、ORM、SSR 等问题时，需要使用 Context7 查询当前官方文档后再做技术选型。

## ADR 拆分

已经沉淀或应沉淀为 ADR 的决策：

- 选择 Go + Gin 作为后端 API 技术栈。
- 选择 Next.js + React 作为前端技术栈。
- 选择 sqlc + pgx 作为 Go 数据访问层。
- 已有 ADR-004 记录对象存储托管媒体资源。

后续还可能补充：

- 搜索方案选择。
- Redis 队列 / 缓存引入时机。
- 对象存储服务商和上传实现细节。
