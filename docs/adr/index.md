# 架构决策记录目录

架构决策记录（ADR，Architecture Decision Records）用于简短、稳定地沉淀已经拍板的关键架构取舍。它记录为什么做出某项选择以及随之带来的收益与代价，不替代产品需求、设计文档或技术选型征求意见稿（RFC）。

## 编写约定

每篇决策记录依次写清四个部分：**状态**（已接受、提议中或已被取代）、**背景**（触发决策的具体痛点或约束）、**决定**（明确选定的方案及必须遵守的边界）和**影响**（选择带来的直接收益、新增代价与后续维护要求），文末附对应正式设计文档的相对链接。

## 已接受的架构决策

- [ADR-001：使用 Work 作为核心作品实体](./001-use-work-as-core-entity.md)
- [ADR-002：拆分 Work、ResourceRelease 和 DownloadMirror](./002-separate-work-release-and-download-mirror.md)
- [ADR-003：使用分离的状态维度](./003-use-separated-state-dimensions.md)
- [ADR-004：使用对象存储托管媒体资源](./004-store-media-in-object-storage.md)
- [ADR-005：使用 ExternalSourceRef 记录外部来源引用](./005-use-external-source-ref.md)
- [ADR-006：使用混合后台入口管理发布流程](./006-use-hybrid-admin-entry-for-publishing.md)
- [ADR-007：使用 Go 和 Gin 构建后端 API](./007-use-go-gin-for-backend-api.md)
- [ADR-008：使用 Next.js 和 React 构建前端](./008-use-nextjs-react-for-frontend.md)
- [ADR-009：使用 sqlc 和 pgx 作为 Go 数据访问层](./009-use-sqlc-pgx-for-data-access.md)
- [ADR-010：确定 MVP 后端 Go 分层架构与离线导入落地契约](./010-backend-layered-architecture-and-import-contract.md)
- [ADR-011：使用 BIGINT 内容主键与 Base36 作品短码](./011-use-bigint-ids-and-base36-work-slugs.md)

## 后续候选决策

- 独立搜索引擎的引入条件与选型。
- 对象存储服务商、数据库迁移工具及大文件上传工程细节。
- Redis 作为缓存或异步任务队列的引入时机。
