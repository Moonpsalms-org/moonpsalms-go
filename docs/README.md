# Moonpsalms-go 文档索引

> **维护口径（MVP 阶段）**
>
> - **唯一活跃文档**：[MVP 施工规范](./product/MVP_SCOPE.md)（配合仓库根目录 `TODOs.md` 与实际 SQL/代码使用）。
> - **冻结归档区**：下方其余文档（PRD、系统设计、RFC/ADR、规划备忘）代表远期完整蓝图与历史决策背景，MVP 阶段不再同步维护，避免文档与代码双份维护内耗；上线后再按需解冻迭代。

按完整站点浏览可从[文档首页](./index.md)进入。

## 活跃施工区

- [MVP 施工规范](./product/MVP_SCOPE.md)：MVP 范围、旧站迁移要求、5 条架构护栏、已冻结技术栈与验收标准。
- [后端代码架构（MVP 定稿）](./drafts/BACKEND_ARCHITECTURE.md)：目录布局、分包与依赖规则、7 张主表 DDL 草案、JSONL v1.0 映射与核心业务契约（对应 [ADR-010](./adr/010-backend-layered-architecture-and-import-contract.md)）。
- [离线导入暂存库设计](./drafts/STAGING_DATABASE.md)：`moonpsalms_staging` 4 表结构、采集归属规则、三条执行护栏与版本化 JSONL 交接契约。

## 远期蓝图归档区（冻结参考）

### 产品文档

- [产品需求文档](./product/PRD.md)：长期产品定位、目标用户、内容频道原则和权限演进规划。

### 设计文档

- [领域模型设计](./design/DOMAIN_MODEL.md)：核心实体职责与命名约束、作品与资源归属边界、搜索对象、状态维度和删除策略。
- [资源模型设计](./design/RESOURCE_MODEL.md)：资源发布项分类维度、本地化与语言联动、下载分流来源和批量维护要求。
- [虚拟资源文件系统设计](./design/VIRTUAL_RESOURCE_FILESYSTEM.md)：站内对象存储文件包、可见性与删除联动，以及后续虚拟目录与私有只读 WebDAV 规划。
- [后台发布工作流设计](./design/PUBLISHING_WORKFLOW.md)：混合管理入口、发布流程、发布校验、最后可用资源拦截和发布后维护。
- [媒体资源设计](./design/MEDIA_ASSET.md)：对象存储托管、直传与外部导入、引用与清理规则、对账和图片分级。
- [外部元数据导入设计](./design/METADATA_IMPORT.md)：数据源分工、外部来源引用、多语言介绍、导入覆盖、作品分级推导和官方购入链接。

### 决策文档

- [技术栈 RFC](./decisions/TECH_STACK_RFC.md)：已收敛的技术栈结论、评估维度、关键取舍和待定技术项。
- [架构决策记录目录](./adr/index.md)：已接受的九项核心架构决策及其影响。

### 规划与开发

- [个人开发者工作流](./planning/SOLO_DEV_WORKFLOW.md)：开发切片推进节奏、上线前核验和上线后迭代顺序。
- [项目规划备忘录](./planning/PROJECT_NOTES.md)：前期背景、参考项目观察与历史讨论脉络。
- [待专项评估问题](./planning/TODO_POINT.md)：等待后续专项设计的零散问题。
