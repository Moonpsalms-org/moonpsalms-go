# 虚拟资源文件系统设计草案

本文档记录后台虚拟目录、S3 下载资源文件和私有只读 WebDAV 的设计方向。它补充 `ResourceRelease`、`DownloadMirror` 和对象存储模型，不替代现有资源模型。

当前范围分为两层：

- MVP 阶段实现 `ResourceFileSet` / `ResourceFile` 的最小文件资产模型，用来记录对象存储下载文件和 `ResourceRelease` 的归属关系。
- 后续迭代在这个模型上实现后台虚拟目录、WebDAV、命名模板和 S3 原始路径视图。

## 目标

完整虚拟资源文件系统的目标是解决站长审阅和取回站内 S3 下载资源文件的问题：

- 后台提供接近文件管理器的虚拟目录视图。
- 私有 WebDAV 只读暴露同一套虚拟目录，方便从 S3 取回文件。
- 虚拟目录只展示下载资源文件，例如游戏本体、补丁、OST、资料包、存档、MOD 和工具包。
- 封面、图库、正文图片等 `MediaAsset` 不进入后续虚拟资源目录。
- 百度网盘、夸克、磁链、自定义链接等外部分流不进入 WebDAV。

MVP 阶段只实现底层文件资产模型，不实现完整虚拟目录和 WebDAV。完整虚拟资源文件系统的非目标：

- 不做 WebDAV 写入、移动、重命名或删除。
- 不把 S3 object key 当作人工维护目录。
- 不通过扫描 S3 路径反推业务归属。

## 核心模型

虚拟资源文件系统使用结构化资源模型作为事实来源：

```text
Work
  ResourceRelease
    ResourceFileSet
      ResourceFile

    DownloadMirror
      provider = s3 时引用 ResourceFileSet
```

职责划分：

```text
Work
  作品 / 内容主体。

ResourceRelease
  资源语义。表示某个作品下的一份资源发布项，例如 PC 官中本体、汉化补丁、OST、资料包。

ResourceFileSet
  站内 S3 下载文件包。表示一组属于同一资源发布项、需要一起审阅、取回或作为对象存储下载入口目标的真实文件。

ResourceFile
  单个 S3 object。保存 bucket、object_key、显示文件名、大小、checksum、content_type 和排序等信息。

DownloadMirror
  统一下载入口。可以是百度网盘、夸克、磁链、自定义链接或 S3。
```

`DownloadMirror` 是统一下载入口模型。一个 `DownloadMirror` 始终表示一个下载入口，不同 provider 只影响这个入口如何解析。

外部分流的 `DownloadMirror` 保存外部链接、提取码和其他 provider 所需信息。S3 / 对象存储类型的 `DownloadMirror` 不直接保存一组文件字段，而是必须引用且只引用一个 `ResourceFileSet`。

`ResourceFileSet` 独立存在，不作为 `DownloadMirror` 的内嵌子结构。它是 S3 / 对象存储下载入口背后的文件包，不是链接本身。一个 `ResourceFileSet` 可以包含一个或多个 `ResourceFile`；即使对象存储分流只有一个文件，也必须通过 `ResourceFileSet -> ResourceFile` 表达。

MVP 阶段只要求这套关系可以被后台录入和维护：

```text
ResourceRelease
  -> ResourceFileSet
  -> ResourceFile

DownloadMirror(provider = s3)
  -> ResourceFileSet
```

虚拟目录和 WebDAV 只是后续读取这套关系的展示 / 访问方式。

## 为什么 ResourceFileSet 独立

`ResourceFileSet` 表示站内真实文件资产，`DownloadMirror` 表示前台下载入口。两者相关但生命周期不同。

独立建模可以避免：

- 同一批 S3 文件因不同下载出口被重复建模。
- WebDAV、后台审阅、S3 对账被绑定到前台下载入口。
- `DownloadMirror` 混入大量仅 S3 文件需要的字段。
- 文件上传、校验、审阅阶段必须先存在前台分流。

推荐关系：

```text
DownloadMirror
  provider = s3
  resource_file_set_id = ...
```

外部分流不引用 `ResourceFileSet`。

## 文件包和分卷

一个 `ResourceRelease` 可以有多个 `ResourceFileSet`。一个 `ResourceFileSet` 可以包含一个或多个 `ResourceFile`。

示例：

```text
Work: Agal
  ResourceRelease: PC 官中本体
    ResourceFileSet: [PC][官中]Agal
      ResourceFile: Agal.part1.rar
      ResourceFile: Agal.part2.rar
      ResourceFile: Agal.part3.rar

  ResourceRelease: 汉化补丁
    ResourceFileSet: 汉化补丁 v1.2
      ResourceFile: patch.zip
```

`ResourceFileSet` 可以描述：

```text
single_file
  单文件资源。

multi_part_archive
  分卷压缩包。

directory_bundle
  逻辑目录包。

loose_files
  多个松散文件。
```

后续虚拟目录中，`ResourceFileSet` 建议始终显示为目录。即使文件包里只有一个 zip，也保持目录形态，避免后续增加说明文件或分卷时路径从文件变成目录。

## 状态设计

状态命名应和现有文档保持一致，避免为每个实体发明一套完全不同的状态。

现有状态维度：

```text
publication_state
  draft / published / taken_down
  用于 Work 和 ResourceRelease，表示是否进入前台展示流程。

availability_state
  active / broken / disabled
  用于 DownloadMirror，表示分流是否可用或是否暂停展示。

deleted_at / 回收站
  用于删除，不进入普通业务状态。
```

`ResourceFileSet` 不使用 `publication_state`，因为它不是内容页或下载入口。MVP 阶段可先保存可见性状态并默认 `visible`，后续虚拟目录和 WebDAV 再完整使用这些状态做筛选。建议使用收紧后的文件可见性状态：

```text
visible
  文件包可在后台虚拟目录和私有 WebDAV 默认视图中显示。

hidden
  管理员主动隐藏文件包。适用于临时整理、暂不暴露、旧资源归档或 S3 分流暂停但文件本身仍可信的情况。
  WebDAV 默认不显示，后台可切换查看。

rejected
  文件包被判定为脏资源、错误资源或不应继续使用。适用于上传错文件、文件损坏、分卷不完整、内容不匹配、重复污染或来源不可信的情况。
  WebDAV 默认不显示，后台可切换查看并处理。
```

暂不使用 `dirty` 作为正式状态名，避免语义口语化。文案中可以把 `rejected` 显示为“脏资源 / 已拒绝”。

## DownloadMirror 和 ResourceFileSet 状态关系

不要在 `DownloadMirror` 里复制一份 `ResourceFileSet.visibility_state`。复制状态容易出现双写不一致。

S3 分流应通过引用读取文件包状态：

```text
S3 DownloadMirror 前台可展示，当且仅当：
  DownloadMirror.availability_state = active
  ResourceFileSet.visibility_state = visible
  所属 ResourceRelease 满足发布和可用性规则
```

外部分流不受 `ResourceFileSet.visibility_state` 影响，因为它们不引用站内 S3 文件包：

```text
外部 DownloadMirror 前台可展示，当且仅当：
  DownloadMirror.availability_state = active
  所属 ResourceRelease 满足发布和可用性规则
```

因此 `DownloadMirror 状态 + ResourceFileSet 状态` 不是两个互相复制的字段，而是读取模型中的派生规则。

后台操作可以提供联动动作：

```text
隐藏 S3 分流并隐藏文件包
  将 DownloadMirror.availability_state 设为 disabled
  将 ResourceFileSet.visibility_state 设为 hidden

拒绝文件包
  将 ResourceFileSet.visibility_state 设为 rejected
  所有关联 S3 DownloadMirror 派生为不可展示

恢复文件包
  将 ResourceFileSet.visibility_state 设为 visible
  是否恢复关联 S3 DownloadMirror 由管理员确认
```

可以先实现强约束：

- 引用 `hidden` 或 `rejected` 文件包的 S3 `DownloadMirror` 不允许前台展示。
- 将文件包改为 `hidden` 或 `rejected` 时，自动禁用关联 S3 `DownloadMirror`。
- 将文件包恢复为 `visible` 时，不自动恢复 `DownloadMirror`，由管理员显式恢复。

这样可以避免意外把曾经隐藏或拒绝的资源重新公开。

## 删除 DownloadMirror 时的虚拟目录行为

删除 `DownloadMirror` 默认只删除下载入口，不删除 `ResourceFileSet` 或 `ResourceFile`。

原因：

- 虚拟目录和 WebDAV 的事实来源是 `ResourceFileSet.visibility_state`，不是 `DownloadMirror` 是否存在。
- 删除前台下载入口不一定表示站内文件应被删除或隐藏。
- 站长可能只是移除一个 S3 前台入口，但仍需要在后台目录或 WebDAV 中取回文件。
- 真实 S3 文件删除应走单独的文件清理流程，不能由删除下载入口隐式触发。

默认规则：

```text
删除外部 DownloadMirror
  不影响 ResourceFileSet。

删除 S3 DownloadMirror
  删除或软删除这个下载入口。
  不改变 ResourceFileSet.visibility_state。
  该文件包仍按自身 visibility_state 决定是否出现在后台虚拟目录和 WebDAV 中。
```

后台可以提供显式联动选项：

```text
只删除 S3 分流
  文件包保持 visible / hidden / rejected 原状态。

删除 S3 分流并隐藏文件包
  将 ResourceFileSet.visibility_state 设为 hidden。

删除 S3 分流并拒绝文件包
  将 ResourceFileSet.visibility_state 设为 rejected。
```

如果一个 `ResourceFileSet` 不再被任何 S3 `DownloadMirror` 引用，它仍然可以作为“仅后台文件包”存在。后台虚拟目录应能筛选这类文件包，便于站长判断是继续保留、重新创建 S3 分流、隐藏、拒绝，还是进入后续清理流程。

## 虚拟目录规则

虚拟目录从数据库字段生成，不等同于 S3 object key。

示例：

```text
Gal/
  Agal/
    本体资源/
      [PC][官中]Agal/
        Agal.part1.rar
        Agal.part2.rar
        Agal.part3.rar
    补丁工具/
      汉化补丁 v1.2/
        patch.zip
```

目录段可以由以下字段生成：

- `Work` 主频道 / 主分类。
- `Work` 标题或受控显示名。
- `ResourceRelease` 展示分组。
- `ResourceRelease` 资源标题 / 显示名。
- `ResourceFileSet` 显示名。
- `ResourceFile` 显示文件名。

后续可以增加命名模板：

```text
资源站默认模式
月谣命名模式
S3 原始路径模式
```

S3 原始路径模式只用于后台排查和对账，不作为主要人工目录。

## WebDAV 范围

后续 WebDAV：

- 仅管理员私有使用。
- 只读。
- 只暴露 `ResourceFileSet.visibility_state = visible` 的下载资源文件。
- 读取文件时从虚拟路径解析到 `ResourceFile`，再读取对应 S3 object。
- 不暴露 `MediaAsset`。
- 不暴露外部分流。

后台虚拟目录可以提供筛选开关，查看 `hidden` 或 `rejected` 文件包；WebDAV 默认不显示这些文件包。

## 待定问题

- `ResourceFile` 是否需要保存 ETag、checksum 算法、last_modified 和 storage_provider。
- WebDAV 是否需要单独的访问 token、IP 限制或 basic auth。
- 命名模板的占位符和冲突处理规则。
- 当两个虚拟路径重名时，是追加短 ID、拒绝保存，还是要求管理员手动改显示名。
