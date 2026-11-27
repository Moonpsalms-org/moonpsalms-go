# Moonpsalms-go 文档

Moonpsalms-go 是一个面向二次元游戏内容的资源分享站项目。本仓库目前仅包含设计与规划文档及 VitePress 文档站点，尚未包含后端或前端业务代码；各文档描述的是已确认的产品范围、业务规则、系统设计和技术选型要求，不代表功能已经实现或上线。

每项重要规则只在对应的主要文档中完整维护，其余页面只保留必要摘要和链接。

## 推荐阅读顺序

1. [产品需求文档](./product/PRD.md)：了解项目目标、用户范围、内容频道原则和后续权限规划。
2. [MVP 范围](./product/MVP_SCOPE.md)：明确第一版可上线产品的最小闭环、非目标和完成标准。
3. [领域模型设计](./design/DOMAIN_MODEL.md)：理解作品、资源发布项、下载分流、状态维度与删除策略。
4. [资源模型设计](./design/RESOURCE_MODEL.md)：查看资源分类维度、语言联动规则、分流来源和批量维护要求。
5. [虚拟资源文件系统设计](./design/VIRTUAL_RESOURCE_FILESYSTEM.md)：了解站内对象存储文件包规则，以及后续虚拟目录与只读 WebDAV 规划。
6. [后台发布工作流设计](./design/PUBLISHING_WORKFLOW.md)：掌握管理员发布流程、发布校验和最后可用分流拦截规则。
7. [媒体资源设计](./design/MEDIA_ASSET.md)与[外部元数据导入设计](./design/METADATA_IMPORT.md)：查看媒体托管清理、图片安全分级、外部来源映射与官方链接规则。
8. [技术栈 RFC](./decisions/TECH_STACK_RFC.md)与[架构决策记录目录](./adr/)：核对已收敛的技术栈与核心架构取舍。

## 文档分区

### 产品文档

- [产品需求文档](./product/PRD.md)：产品定位、目标用户、内容分类原则与演进边界。
- [MVP 范围](./product/MVP_SCOPE.md)：第一版必须实现的能力、暂不包含的范围、上线标准与范围判断规则。

### 设计文档

- [领域模型设计](./design/DOMAIN_MODEL.md)：核心实体命名与边界、搜索对象语义、状态维度和删除策略。
- [资源模型设计](./design/RESOURCE_MODEL.md)：资源发布项的结构化维度、下载分流统一入口和批量维护能力。
- [虚拟资源文件系统设计](./design/VIRTUAL_RESOURCE_FILESYSTEM.md)：站内对象存储文件包模型、可见性联动，以及后续虚拟目录和私有只读 WebDAV 规划。
- [后台发布工作流设计](./design/PUBLISHING_WORKFLOW.md)：后台混合入口、发布流程、发布校验与发布后维护拦截。
- [媒体资源设计](./design/MEDIA_ASSET.md)：对象存储托管、上传与导入、生命周期清理、对账与图片分级。
- [外部元数据导入设计](./design/METADATA_IMPORT.md)：数据源分工、外部来源引用、多语言介绍、导入覆盖与官方购入链接。

### 决策文档

- [技术栈 RFC](./decisions/TECH_STACK_RFC.md)：技术选型结论、评估维度、主要取舍和待补充选型项。
- [架构决策记录目录](./adr/)：已经接受的关键架构决策及影响说明。

### 规划与开发

- [个人开发者工作流](./planning/SOLO_DEV_WORKFLOW.md)：文档站点操作命令、垂直切片开发节奏、上线核验清单与上线后迭代优先级。
- [项目规划备忘录](./planning/PROJECT_NOTES.md)：前期背景、参考项目观察与尚未收敛的讨论脉络，不替代正式文档。
- [待专项评估问题](./planning/TODO_POINT.md)：尚未进入正式设计的零散专项议题。

## 维护约定

- 尚未成熟的想法先记录在[项目规划备忘录](./planning/PROJECT_NOTES.md)或[待专项评估问题](./planning/TODO_POINT.md)，不直接写入正式规则。
- 形成共识后直接更新对应的主要文档，并同步删除或替换被取代的旧条款，不保留互相矛盾的说法。
- 技术方案比较先在 RFC 中收敛，确定后再沉淀为架构决策记录。
