# Architecture Decision Records

本目录用于记录已经做出的关键架构决策。

ADR 应该短小、稳定、可追溯。它不替代 PRD、设计文档或 RFC。

## 建议格式

```markdown
# ADR-XXX: 决策标题

## Status

Accepted / Proposed / Superseded

## Context

为什么需要做这个决策。

## Decision

最终选择是什么。

## Consequences

这个选择带来的好处、代价和后续影响。
```

## 已接受 ADR

- [ADR-001: 使用 Work 作为核心作品实体](./001-use-work-as-core-entity.md)
- [ADR-002: 拆分 Work、ResourceRelease 和 DownloadMirror](./002-separate-work-release-and-download-mirror.md)
- [ADR-003: 使用分离的状态维度](./003-use-separated-state-dimensions.md)
- [ADR-004: 使用对象存储托管媒体资源](./004-store-media-in-object-storage.md)
- [ADR-005: 使用 ExternalSourceRef 记录外部来源引用](./005-use-external-source-ref.md)
- [ADR-006: 使用混合后台入口管理发布流程](./006-use-hybrid-admin-entry-for-publishing.md)
- [ADR-007: 使用 Go 和 Gin 构建后端 API](./007-use-go-gin-for-backend-api.md)
- [ADR-008: 使用 Next.js 和 React 构建前端](./008-use-nextjs-react-for-frontend.md)
- [ADR-009: 使用 sqlc 和 pgx 作为 Go 数据访问层](./009-use-sqlc-pgx-for-data-access.md)

## 后续候选 ADR

- 搜索方案选择。
- 对象存储服务商和上传实现细节。
