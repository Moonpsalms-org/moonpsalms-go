# Moonpsalms-go 文档

Moonpsalms-go 是一个 ACG 游戏资源站 / 资源库项目。当前文档记录第一版产品范围、领域模型、资源发布流程、对象存储、虚拟资源文件系统和技术选型。

## 推荐阅读顺序

1. [PRD（产品需求文档）](./product/PRD.md)
2. [MVP 范围](./product/MVP_SCOPE.md)
3. [领域模型设计](./design/DOMAIN_MODEL.md)
4. [资源模型设计](./design/RESOURCE_MODEL.md)
5. [虚拟资源文件系统设计草案](./design/VIRTUAL_RESOURCE_FILESYSTEM.md)
6. [技术栈 RFC（征求意见稿）](./decisions/TECH_STACK_RFC.md)
7. [ADR（架构决策记录） 目录](./adr/)

## 文档分区

### 产品文档

- [PRD（产品需求文档）](./product/PRD.md)：产品目标、用户范围、第一版功能边界和阶段规划。
- [MVP 范围](./product/MVP_SCOPE.md)：第一版可上线产品的最小范围、非目标和完成标准。

### 设计文档

- [领域模型设计](./design/DOMAIN_MODEL.md)：核心实体、对象关系、状态维度和删除策略。
- [资源模型设计](./design/RESOURCE_MODEL.md)：`ResourceRelease`、`DownloadMirror`、资源分类、分流和批量维护。
- [虚拟资源文件系统设计草案](./design/VIRTUAL_RESOURCE_FILESYSTEM.md)：`ResourceFileSet`、`ResourceFile`、后台虚拟目录和私有只读 WebDAV。
- [后台发布工作流设计](./design/PUBLISHING_WORKFLOW.md)：站长发布、导入、上传、发布校验和发布后维护流程。
- [媒体资源设计](./design/MEDIA_ASSET.md)：`MediaAsset`、对象存储上传、清理规则和图片分级。
- [外部元数据导入设计](./design/METADATA_IMPORT.md)：数据源分工、`ExternalSourceRef`、多语言介绍、导入记录和 NSFW 推导。

### 决策文档

- [技术栈 RFC（征求意见稿）](./decisions/TECH_STACK_RFC.md)：RFC 是 Request for Comments，用来记录待讨论方案、评估维度、推荐结论和后续决策入口。
- [ADR（架构决策记录） 目录](./adr/)：已经接受的关键架构决策记录。

### 规划备忘录

- [项目规划备忘录](./planning/PROJECT_NOTES.md)：历史上下文、临时想法、共识来源和待决策问题。
- [个人开发者工作流](./planning/SOLO_DEV_WORKFLOW.md)：从范围冻结、技术选型、实现计划、开发、上线到迭代的推荐流程。
- [待办点](./planning/TODO_POINT.md)：尚未整理进正式文档的零散问题。

## 使用约定

- 新想法尚未成熟时，先记录在规划备忘录。
- 形成共识后，迁移或同步到对应正式文档。
- 技术方案比较先写 RFC，最终决策再沉淀为 ADR。
