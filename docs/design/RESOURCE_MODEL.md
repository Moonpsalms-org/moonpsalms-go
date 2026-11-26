# 资源模型设计

本文档描述 `ResourceRelease` 和 `DownloadMirror` 的业务维度、分类规则、下载来源和批量维护能力。

## ResourceRelease 核心思路

- 一个 `Work` 下可以有多个 `ResourceRelease`。
- 一个 `ResourceRelease` 表示一个可维护、可展示、可下载的资源发布项。
- 一个 `ResourceRelease` 下可以有多个 `DownloadMirror`。
- `ResourceRelease` 不只靠一个类型字段表达，而是由多个受控维度共同描述。

## ResourceRelease 维度

```text
展示分组 / 资源分区
  用于详情页资源区的顶层分组，例如本体资源、补丁工具、附属资料。

资源类型
  表示资源发布项是什么，例如本体、整合版、DLC、汉化补丁、其他补丁、OST、资料集、攻略、存档、MOD、工具等。

翻译 / 本地化状态
  表示资源的翻译来源或本地化状态，例如生肉、民汉、官中、机翻、无关 / 不适用。

语言
  表示资源支持的具体语言，例如日文、简体中文、繁体中文、英文、其他。

平台
  表示资源运行或使用的平台，例如 Windows、Android、macOS、Linux、Switch、PSP、模拟器、其他。

下载分流
  表示实际下载来源，例如官方盘、对象存储、自定义网盘、磁链等。

发布状态 / 可用性
  发布状态表示资源发布项是否进入前台展示流程。
  可用性由资源维护标记和 DownloadMirror 状态共同推导。

备注
  表示安装说明、运行说明、资源差异、密码说明等补充信息。
```

## 游戏类 Work 的展示分组

第一版游戏类 `Work` 使用三个展示分组：

```text
本体资源
  游戏本体、整合版、DLC。

补丁工具
  汉化补丁、升级补丁、其他补丁、工具、MOD、存档。

附属资料
  OST、设定集、攻略、CG 包、其他资料。
```

暂不把攻略、存档、MOD 拆成独立展示分组。

后续 OST、ASMR、Books 等非游戏主频道可以定义自己的展示分组，不必强行复用游戏类分组。

## 资源类型候选

```text
full_game
bundle
dlc
update_patch
localization_patch
other_patch
tool
mod
save
ost
artbook
strategy
material
other
```

## 翻译 / 本地化状态

```text
raw
  生肉。通常允许选择日文或其他原始语言。

fan_translated
  民间汉化。通常允许选择简体中文、繁体中文。

official_chinese
  官方中文。通常允许选择简体中文、繁体中文。

machine_translated
  机翻。通常允许选择简体中文、繁体中文，也可后续扩展其他目标语言。

not_applicable
  不适用。用于 OST、设定集、工具、存档等不适合用翻译状态描述的资源。
```

语言联动规则：

```text
raw
  可选：日文、英文、其他原始语言。

fan_translated
  可选：简体中文、繁体中文。

official_chinese
  可选：简体中文、繁体中文。

machine_translated
  可选：简体中文、繁体中文。

not_applicable
  可不填，或按资源类型决定是否允许选择语言。
```

## 设计约束

- 资源展示分组和资源类型都应是受控选项。
- 不同主频道可以有不同的资源展示分组和资源类型白名单。
- 资源主类型采用单选。一个 `ResourceRelease` 只能有一个主资源类型。
- 资源展示分组采用单选。一个 `ResourceRelease` 只能属于一个详情页资源展示分组。
- 资源展示分组可以由资源主类型默认推导，但后台可以在受控范围内调整。
- 其他属性拆到独立维度，例如翻译 / 本地化状态、具体语言、平台、下载来源、资源状态等。
- OtoAme 支持多选类型，但多选容易混合“资源形态”和“语言状态”。本项目不照搬该做法。
- 民汉、官中、生肉、机翻已决定从资源类型中拆出，单独归入翻译 / 本地化状态维度。
- 语言、平台可以多选。
- 下载分流必须独立建模，不能塞在备注或正文里。
- 展示顺序应由统一配置控制，不能依赖创建顺序。

## ResourceRelease 第一版必填信息

- 所属 `Work`。从当前作品创建时自动带上。
- 发布状态。默认 draft，发布后为 published。
- 展示分组。例如本体资源、补丁工具、附属资料。
- 资源主类型。例如本体、整合版、DLC、升级补丁、汉化补丁、其他补丁、工具、MOD、存档、OST、设定集、攻略、资料、其他。
- 本地化状态。例如生肉、民汉、官中、机翻、不适用。
- 语言。受本地化状态约束。
- 平台。例如 Windows、Android、macOS、Linux、Switch、PSP、模拟器、其他、不适用。
- 资源标题 / 显示名。可自动生成，但必须有最终展示名。
- 版本 / 发行标识。例如 v1.0、Steam 版、DLsite 版、完整汉化版、补丁 v2。
- 资源发布日期或更新日期。没有精确日期时可以先使用资源入库日期。
- 排序。控制同一 `Work` 下多个资源发布项的展示顺序。
- 可用性覆盖标记。例如 normal / maintenance。

## ResourceRelease 第一版可选信息

- VNDB release ID / rid。
- 安装说明。
- 游玩说明。
- 注意事项。
- 资源差异说明。
- 分级 / 审查信息。
- 来源备注。
- 解压密码默认值。可为空，但字段应在 `ResourceRelease` 层存在，`DownloadMirror` 可以覆盖。

## DownloadMirror 核心原则

- `DownloadMirror` 是统一下载入口模型，也是可运营对象，不是正文里的链接。
- 一个 `ResourceRelease` 可以有多个 `DownloadMirror`。
- 一个 `DownloadMirror` 表示一个下载入口。不同 provider 只影响这个入口如何解析。
- 所有 `DownloadMirror` 在数据层平级挂在同一个 `ResourceRelease` 下。
- 前台展示时可以按来源、推荐状态、排序值和可用状态组织。
- 后台需要支持批量新增、批量替换、批量标记失效、按来源过滤等操作，以解决多网盘维护成本高的问题。

provider 规则：

- 外部网盘、磁链、自定义链接、官方资源盘等 `DownloadMirror` 保存外部链接、提取码和其他 provider 所需信息。
- S3 / 对象存储类型的 `DownloadMirror` 不直接保存一组文件字段，而是引用一个 `ResourceFileSet`。
- 一个 S3 / 对象存储 `DownloadMirror` 必须引用且只引用一个 `ResourceFileSet`。
- 一个 `ResourceFileSet` 可以包含一个或多个 `ResourceFile`。即使对象存储分流只有一个文件，也必须通过 `ResourceFileSet -> ResourceFile` 表达。
- `ResourceFileSet` 是对象存储下载入口背后的文件包，不是外部链接本身。

## DownloadMirror 信息

- 所属 `ResourceRelease`。
- 来源平台。
- 下载链接。对象存储类型可以由引用的 `ResourceFileSet` 派生或生成，不必保存裸外链。
- 提取码，可选。
- 解压密码覆盖，可选。
- 文件大小。
- 排序 / 推荐。
- 可用状态：active / broken / disabled。
- 备注，可选。

待设计：

- 文件大小使用字符串、结构化数值，还是两者同时保存。
- S3 / 对象存储类型 `DownloadMirror` 的展示链接是实时签名生成、后台生成，还是由下载服务间接转发。
- 解压密码是放在 `ResourceRelease` 默认值上，还是每个 `DownloadMirror` 都独立维护，或两者组合。
- 分流可用状态和前后台展示状态如何映射。
- 失效检测第一版是否实现，还是只预留字段和手动标记能力。

## 第一版下载来源范围

由于需要从旧站迁移资源，第一版即支持常见外部分流，而不是只做少量来源。

候选来源：

- 百度网盘。
- 夸克网盘。
- PikPak。
- OneDrive。
- Google Drive。
- MEGA。
- 磁链。
- 自定义链接。
- 对象存储。
- 官方资源盘。

最终 provider 标识、展示名称、排序、是否需要提取码、是否允许失效检测等规则待后续细化。

## 批量维护能力

第一版需要支持：

- 批量添加分流。
- 批量替换链接。
- 按 provider / 来源平台筛选。
- 批量标记 broken / disabled。
- 批量调整排序或推荐。
