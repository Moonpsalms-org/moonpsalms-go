# Moonpsalms 文档索引

本文档是项目文档入口。早期讨论记录仍保留在 `planning` 目录，已稳定内容逐步提炼到 `product`、`design`、`decisions` 和 `adr`。

## 产品文档

- [PRD](product/PRD.md)：产品目标、用户范围、第一版功能边界和阶段规划。
- [MVP 范围](product/MVP_SCOPE.md)：第一版可上线产品的最小范围、非目标和完成标准。

## 设计文档

- [领域模型设计](design/DOMAIN_MODEL.md)：核心实体、对象关系、状态维度和删除策略。
- [资源模型设计](design/RESOURCE_MODEL.md)：`ResourceRelease`、`DownloadMirror`、资源分类、分流和批量维护。
- [虚拟资源文件系统设计草案](design/VIRTUAL_RESOURCE_FILESYSTEM.md)：`ResourceFileSet`、`ResourceFile`、后台虚拟目录和私有只读 WebDAV。
- [后台发布工作流设计](design/PUBLISHING_WORKFLOW.md)：站长发布、导入、上传、发布校验和发布后维护流程。
- [媒体资源设计](design/MEDIA_ASSET.md)：`MediaAsset`、对象存储上传、清理规则和图片分级。
- [外部元数据导入设计](design/METADATA_IMPORT.md)：数据源分工、`ExternalSourceRef`、多语言介绍、导入记录和 NSFW 推导。

## 决策文档

- [技术栈 RFC](decisions/TECH_STACK_RFC.md)：技术选型待评估项和后续 RFC 入口。
- [ADR 目录](adr/README.md)：已经接受的关键架构决策记录。

## 规划备忘录

- [项目规划备忘录](planning/PROJECT_NOTES.md)：历史上下文、临时想法、共识来源和待决策问题。
- [个人开发者工作流](planning/SOLO_DEV_WORKFLOW.md)：从范围冻结、技术选型、实现计划、开发、上线到迭代的推荐流程。
- [待办点](planning/TODO_POINT.md)：尚未整理进正式文档的零散问题。

## 使用约定

- 新想法尚未成熟时，先记录在规划备忘录。
- 形成共识后，迁移或同步到对应正式文档。
- 技术方案比较先写 RFC，最终决策再沉淀为 ADR。
