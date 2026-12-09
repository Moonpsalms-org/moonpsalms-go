# Moonpsalms-go 项目文档

Moonpsalms-go 是面向二次元游戏内容的资源分享站（Go + Gin + sqlc + pgx + PostgreSQL，配合 Node.js 离线暂存导入管道）。

本站点按**文档生命周期**将资料划分为四个分区，严格隔离“已落地的代码现状”与“尚未实现的规划规格”。

## 1. 活体现状（As-Built，与当前代码同步）

仅记录仓库中已经实现并可运行的架构、数据流与本地开发流程；代码结构变更时直接在此原地更新：

- [后端架构现状](./architecture.md)：已落地的 Go 包地图、单向依赖护栏、7 张核心表的约束设计意图，以及 JSONL v1.0 幂等入库与字段锁数据流。
- [本地开发与测试指南](./development.md)：`.env` 配置、PostgreSQL 迁移、样本导入、双层测试体系（纯单测与隔离 schema 集成测试）及文档构建命令。
- [离线导入暂存管道](./staging-pipeline.md)：本地 `moonpsalms_staging` 4 表结构、多源采集审核护栏与版本化 JSONL v1.0 导出契约。

## 2. MVP 路线图与待建规格（To-Be，随切片完工向现状收敛）

记录 MVP 阶段的目标边界与尚未编码的模块设计；某个切片落地合并后，其实际结构迁入[后端架构现状](./architecture.md)并从待建规格中移除：

- [MVP 施工规范](./roadmap/mvp-scope.md)：MVP 范围纪律、5 条核心架构护栏、技术栈与上线验收清单。
- [待实现后端切片规格](./roadmap/upcoming-slices.md)：待开发的在线查询/后台三态 `PATCH`、`auth` 会话鉴权、`media` 对象存储上传与转存、发布校验与最后可用分流守卫。

## 3. 架构决策记录（ADR，冻结历史）

按时间顺序记录单一重大架构与技术选型的背景、决定与代价，已接受的记录作为历史档案保留：

- [架构决策记录目录（ADR-001 ~ ADR-010）](./adr/index.md)

## 4. 远期蓝图归档（冻结参考，MVP 期间只读不维护）

项目启动前期形成的产品全貌愿景、远期系统设计与讨论备忘，供 MVP 上线后规划后续迭代时按需查阅：

- 产品与选型背景：[产品需求文档（PRD）](./archive/prd.md)、[技术栈 RFC](./archive/tech-stack-rfc.md)
- 远期领域设计：[领域模型](./archive/design/DOMAIN_MODEL.md)、[资源模型](./archive/design/RESOURCE_MODEL.md)、[虚拟资源文件系统](./archive/design/VIRTUAL_RESOURCE_FILESYSTEM.md)、[后台发布工作流](./archive/design/PUBLISHING_WORKFLOW.md)、[媒体资源](./archive/design/MEDIA_ASSET.md)、[外部元数据导入](./archive/design/METADATA_IMPORT.md)
- 早期规划备忘：[个人开发者工作流](./archive/planning/SOLO_DEV_WORKFLOW.md)、[项目规划备忘录](./archive/planning/PROJECT_NOTES.md)、[待专项评估问题](./archive/planning/TODO_POINT.md)
