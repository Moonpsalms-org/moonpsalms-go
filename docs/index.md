# Moonpsalms-go 文档

> **当前阶段阅读指引（MVP 开发期）**
>
> 本仓库文档分为**活跃施工区**与**远期蓝图归档区**：
> - **活跃施工区（写 MVP 时只看这里）**：[MVP 施工规范](./product/MVP_SCOPE.md) + 仓库根目录 `TODOs.md` + 后续实际代码与 SQL 迁移文件。
> - **远期蓝图归档区（MVP 期间冻结，只读不维护）**：`PRD.md`、`docs/design/*`、`docs/adr/*`、`docs/decisions/*`、`docs/planning/*` 记录了项目完整愿景与前期深度思考。MVP 开发期间**不需要同步修改或反复回翻**，等 MVP 上线进入对应迭代时再按需查阅。

Moonpsalms-go 是一个面向二次元游戏内容的资源分享站项目。本仓库目前仅包含设计与规划文档及 VitePress 文档站点，尚未包含后端或前端业务代码。

## 活跃施工区

- [MVP 施工规范](./product/MVP_SCOPE.md)：**MVP 阶段唯一施工事实来源**，包含精简后的第一版范围、旧站迁移要求、**5 条架构护栏**、已冻结的技术栈与上线标准。
- [后端代码架构（MVP 定稿）](./drafts/BACKEND_ARCHITECTURE.md)：目录布局、分包与依赖规则、7 张主表 DDL 草案、JSONL v1.0 映射与核心业务契约（对应 [ADR-010](./adr/010-backend-layered-architecture-and-import-contract.md)）。
- [离线导入暂存库设计](./drafts/STAGING_DATABASE.md)：`moonpsalms_staging` 4 表结构、采集归属规则、三条执行护栏与版本化 JSONL 交接契约。

## 远期蓝图归档区（冻结参考）

### 产品与决策

- [产品需求文档](./product/PRD.md)：长期产品定位、多频道演进与 Phase 1~3 权限规划。
- [技术栈 RFC](./decisions/TECH_STACK_RFC.md)：技术选型讨论过程与取舍记录。
- [架构决策记录目录](./adr/)：已接受的十项核心架构决策（ADR-001 ~ ADR-010）。

### 远期系统设计

- [领域模型设计](./design/DOMAIN_MODEL.md)：完整核心实体、双实体搜索语义、状态维度与删除策略。
- [资源模型设计](./design/RESOURCE_MODEL.md)：资源分类维度、语言联动规则、多网盘来源与批量维护设想。
- [虚拟资源文件系统设计](./design/VIRTUAL_RESOURCE_FILESYSTEM.md)：站内对象存储文件包（`ResourceFileSet`）、虚拟目录与只读 WebDAV 规划。
- [后台发布工作流设计](./design/PUBLISHING_WORKFLOW.md)：混合后台入口、完整发布校验与最后可用分流拦截规则。
- [媒体资源设计](./design/MEDIA_ASSET.md)：对象存储直传、生命周期清理（GC）、对账与图片分级。
- [外部元数据导入设计](./design/METADATA_IMPORT.md)：多数据源分工、`ExternalSourceRef`、多语言介绍、导入覆盖与官方购入链接。

### 规划与历史上下文

- [个人开发者工作流](./planning/SOLO_DEV_WORKFLOW.md)：垂直切片开发节奏与上线后迭代优先级参考。
- [项目规划备忘录](./planning/PROJECT_NOTES.md)：前期调研笔记、参考项目观察与历史讨论脉络。
- [待专项评估问题](./planning/TODO_POINT.md)：等待后续专项评估的零散议题。
