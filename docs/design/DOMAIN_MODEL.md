# 领域模型设计

本文档定义核心业务概念、对象关系、状态维度和删除策略。它描述领域语义，不提前锁定最终代码字段名、API 字段名或数据库列名。

## 命名原则

已决定使用 `Work` 作为核心领域实体名。

理由：

- `Work` 直接对应前台文案“作品”，理解成本低。
- 它比 Game、VisualNovel、Patch 更宽，可以覆盖 GalGame、VN、RPG、SLG、音声、漫画、设定集、资料集等内容主体。
- 它比 `ACGWork` 更具迁移性，不会把核心模型锁死在 ACG 语境。
- 它比 `Artifact` 更像“内容主体”，不会和构建产物、上传文件、下载包等工程语义冲突。

约束：

- 面向用户可以直接使用“作品”。
- 在 GalGame / VN 优先的第一版页面中，可以在具体场景使用“游戏”“资源”“下载”等更贴近用户动作的文案。
- 面向代码和架构文档使用 `Work`，解释为“作品 / 内容主体”。
- `Work` 只表示领域实体；异步任务、后台任务、工作流不得使用 `work*` 词根，应使用 `Job`、`Task`、`Workflow` 等明确命名。
- `Artifact` 不作为核心作品实体名。后续如需要，可用于文件产物、上传产物、构建产物或对象存储文件等更底层概念。

## 核心实体

```text
Work
  作品 / 内容主体。可以是游戏、VN、RPG、SLG、音声、资料集等。

ResourceRelease
  某个 Work 下可下载、可维护、可分流的资源包或发布项。
  可以是本体的不同 release 版本、DLC、补丁、资料包、OST、存档、MOD、工具等。

DownloadMirror
  某个 ResourceRelease 下的具体下载分流。
  可以是不同网盘、S3、磁链或其他来源。

MediaAsset
  站内托管的媒体文件，例如封面、图库图片、正文图片。

ExternalSourceRef
  站内实体和外部数据源条目之间的对应关系。
  可作为官方 / 购买链接的推导来源，但不承担前台链接展示策略。

OfficialLink
  面向前台展示的正版购入链接或官方页面链接。
  可由 ExternalSourceRef 派生，也可人工维护展示文案、排序、可见性和覆盖 URL。

WorkRelation
  Work 与 Work 之间的语义关系，例如同系列、衍生、原声集、资料集、合集、关联作品，类似 bangumi 的条目关联。

Tag
  标签。用于内容属性、玩法、题材、语言、平台等检索。

Creator / Studio
  制作方、会社、社团或作者。

Submission
  用户提交、补档申请、资源申请。第一阶段预留，后续实现审核流。
```

## 作品和资源边界

已认可原则：

- 作品和资源发布要分开。
- 一个作品可以有多个资源版本。
- 一个资源版本可以有多个下载分流。
- 多网盘分流不应塞进正文里。
- 游戏介绍正文应采用“结构化字段 + 可编辑正文”的组合。

边界草案：

- 游戏本体、DLC、升级补丁、汉化补丁、存档、MOD、工具包，默认作为主 `Work` 下的 `ResourceRelease`。
- 如果 OST、音声、漫画、设定集等内容需要独立详情页、封面、简介、标签、评论、收藏或 SEO，则应单独建 `Work`，并通过 `WorkRelation` 关联回原作品。
- 第一版不应过早允许所有附属类型自由挂载，应先定义资源类型白名单和后台录入规则。

## 搜索对象

搜索应支持多种一等搜索对象，至少包括 `Work` 和 `ResourceRelease`。这类似 VNDB 既可以搜索 VN 主体，也可以搜索 releases。

`Work` 代表作品 / 内容主体，`ResourceRelease` 代表某个作品下可下载、可维护、可分流的具体资源发布项。两者都可以被搜索，但搜索范围、结果类型、展示字段和跳转目标应能区分。

MVP 阶段底层可以共用同一套 `SearchDocument` 或 PostgreSQL 搜索表，通过 `entity_type` 区分来源；这不等于产品语义上只有一种混合搜索结果。

```text
SearchDocument
  entity_type: work / release
  entity_id
  parent_work_id
  title
  subtitle
  category
  release_kind
  tags
  excerpt
  thumbnail_image
  target_url
```

规则：

- 搜索入口应能表达搜索范围，例如全部、作品、资源发布项。全部搜索可以按类型分组展示，避免 `Work` 和 `ResourceRelease` 在同一列表里语义混乱。
- `Work` 搜索结果代表作品主体，目标通常是作品详情页。
- `ResourceRelease` 可以作为搜索结果出现，但通常不会有独立详情页，点击 `ResourceRelease` 搜索结果时，可以进入所属 `Work` 详情页并定位到对应资源区。
- `ResourceRelease` 搜索结果标题应优先使用资源发布项名称，并把主作品名称作为上下文展示，例如“OST / 资料包名称 + 主作品名称”。
- 不应强制要求所有 `ResourceRelease` 都有独立封面或 banner，thumbnail_image 可为空
- OST、设定集、资料包等有明确封面的 `ResourceRelease` 可以使用自己的缩略图；游戏本体、补丁、DLC、存档、MOD、工具等多数情况下可能没有独立图片，可以不展示图片，具体 UI 可以在无图、父 Work 封面回退、自有缩略图之间选择，但搜索模型不强制 release 必须具备图片。需要看日后的 UI 实现需求。
- 搜索结果布局应允许无图列表形态，不应为了少数有独立图片的 release 强制使用大图 banner 或封面卡片。

## 状态维度

`Work`、`ResourceRelease` 和 `DownloadMirror` 的生命周期状态应按语义拆分维度，不把所有含义塞进一个笼统的 `status` 字段。

核心维度：

- 发布状态：对象是否进入前台展示流程，用于 `Work` 和 `ResourceRelease`。候选概念名为 `publication_state`。
- 可用状态：资源或分流当前是否可用，用于 `DownloadMirror`，以及 `ResourceRelease` 的维护 / 补档覆盖。候选概念名为 `availability_state` 或可用性覆盖标记。
- 删除状态：不进入普通业务状态，作为独立数据操作处理。候选实现方式是 `deleted_at`、回收站或类似软删除机制。

## Work 生命周期

`Work` 第一版发布状态暂定为：

```text
draft
published
taken_down
```

含义：

- `draft`：草稿。后台可见，允许信息不完整，允许没有 `ResourceRelease`。适用于新建、导入元数据、编辑中、未完成发布检查等场景。
- `published`：已公开。普通用户可访问，进入列表、搜索和站内展示。资源站型 `Work` 发布时必须通过校验，至少有一条可用 `ResourceRelease`。
- `taken_down`：已下架。后台保留，普通用户不可正常访问，可在整改、补档或风险解除后重新发布。适用于版权风险、违规、误发布、资源长期不可维护、站长主动撤下等场景。

第一版暂不把 `hidden`、`archived`、`removed` 作为核心业务状态。

## ResourceRelease 生命周期

`Work` 和 `ResourceRelease` 都是可发布、可展示的内容对象，因此可以共享发布状态维度。

`ResourceRelease` 第一版发布状态暂定为：

```text
draft
published
taken_down
```

含义：

- `draft`：资源草稿。后台可见，前台不展示，允许没有分流，允许信息不完整。未发布过的草稿资源可以硬删除。
- `published`：资源发布项已进入前台展示流程。它是否当前可下载，需要结合可用性标记和 `DownloadMirror` 状态推导。
- `taken_down`：资源发布项已下架。后台保留，前台不展示，适用于误发布、重复资源、版权风险、质量问题、被新资源替代且不想继续展示等场景。

`ResourceRelease` 不建议把“补档中 / 暂不可用”做成发布状态。更合适的是独立的可用性覆盖标记，例如 `normal`、`maintenance`。

## DownloadMirror 状态

`DownloadMirror` 不是内容页，不需要草稿 / 发布 / 下架这套发布状态。它应使用可用状态维度。

第一版可用状态暂定为：

```text
active
broken
disabled
```

含义：

- `active`：正常展示，可点击或复制。
- `broken`：已失效，后台保留，前台默认不展示或置灰。
- `disabled`：管理员主动暂停展示。适用于链接可能仍有效，但暂时不想提供给用户，例如限流、风险、质量问题、迁移中。

`checking` 不建议作为 `DownloadMirror` 主业务状态。检测中、上次检测成功、上次检测失败、最近检测时间等应作为检测记录字段或检测日志。

## 可用 ResourceRelease 定义

一个 `ResourceRelease` 被视为可用，当且仅当：

- 它处于已发布状态。
- 没有被标记为维护中。
- 至少有一个可用的 `DownloadMirror`。

如果禁用、删除或标记失效最后一个可用 `DownloadMirror` 会导致公开 `Work` 失去最后一条可用资源，后台应拦截，并要求管理员显式选择：

- 补新分流。
- 标记补档中。
- 撤回资源发布项。
- 下架 `Work`。

## 删除策略

删除不进入 `Work` 业务状态，应作为独立的数据操作和数据保留策略处理。

规则：

- 未发布过的 `draft Work` 可以硬删除，适用于误建、导入失败、测试数据等无历史价值的数据。
- 已发布过的 `Work` 默认不硬删除，而是先软删除或进入回收站。
- 软删除后，前台不可访问，普通后台列表不显示，但数据仍可恢复。
- 永久删除是危险操作，只应在确认没有保留价值时执行，并应记录操作日志。
- `taken_down` 表示作品仍在正常管理流程中，只是暂时或长期不对用户开放。
- 删除表示该作品不应继续出现在正常管理流程里。

## 待设计

- 包名 / 模块名仍需后续评估，候选包括 `work / works`、`media`、`title`、`entry` 等。
- 人员 / 公司 / 社团 / 工作人员别名治理需要单独设计。
- 标签体系治理需要单独设计。
- Wiki / 正文版本控制是否需要、何时需要，后续再作为专项评估。
