# ADR-009: 使用 sqlc 和 pgx 作为 Go 数据访问层

## Status

Accepted

## Context

项目核心数据模型包括 `Work`、`ResourceRelease`、`DownloadMirror`、`MediaAsset`、`ExternalSourceRef` 等。业务规则包含发布校验、状态流转、删除拦截、分流批量替换、媒体清理、外部导入和后续搜索筛选。

候选方案包括 sqlc + pgx、GORM 和 Prisma。Prisma 更适合 TypeScript 全栈路线，不适合作为 Go 后端主线。GORM 在国内更常见，CRUD 快，支持 associations、hooks、transactions 和 migrations；但本项目需要大量可审查、可优化、行为明确的 SQL。sqlc 可以从 SQL 生成类型安全 Go 代码，配合 pgx 能较好地保留 PostgreSQL 能力。

## Decision

Go 后端数据访问层使用 sqlc + pgx。

约定：

- 数据库 schema 由迁移工具管理，不使用 GORM AutoMigrate 管理正式 schema。
- 业务查询优先显式编写 SQL。
- sqlc 生成类型安全 Go 代码。
- 事务边界由 service 层显式控制。
- GORM 可作为单独练习项目或未来局部工具，不作为主项目默认数据访问层。

## Consequences

好处：

- SQL 行为清晰，便于审查、优化和排查问题。
- 类型安全比手写 `database/sql` 样板更好。
- 更适合发布校验、批量维护、状态过滤等复杂业务查询。
- 有助于学习 PostgreSQL、事务、索引和数据建模。

代价：

- 初期比 GORM 多写 SQL。
- 对 Go 初学者来说，需要同时学习 SQL、pgx 和 sqlc 生成代码。
- 简单 CRUD 的开发速度可能不如 GORM。

## References

- [技术栈 RFC](../decisions/TECH_STACK_RFC.md)
- [领域模型设计](../design/DOMAIN_MODEL.md)
- [资源模型设计](../design/RESOURCE_MODEL.md)
