# ADR-002: 拆分 Work、ResourceRelease 和 DownloadMirror

## Status

Accepted

## Context

旧站采用 Hexo + OpenList 模式，本质是文章发布 + 后端文件索引 / 存储。主要痛点是更新流程繁杂，尤其是多网盘分流维护成本高。

资源站如果把下载链接、补丁、版本和说明都塞进正文，会导致：

- 多网盘分流难以批量维护。
- 链接失效后难以统计和替换。
- 一个作品下多个版本、DLC、补丁、OST、资料包等内容难以表达。
- 后续用户投稿、补档申请、审核流难以接入。

参考 TouchGal / OtoAme 的成熟形态后，确认需要把作品主体、资源发布项和具体分流拆开建模。

## Decision

核心资源模型采用三层结构：

```text
Work
  作品 / 内容主体。

ResourceRelease
  Work 下可下载、可维护、可分流的资源发布项。

DownloadMirror
  ResourceRelease 下的具体下载分流。
```

原则：

- 一个 `Work` 可以有多个 `ResourceRelease`。
- 一个 `ResourceRelease` 可以有多个 `DownloadMirror`。
- 多网盘分流不进入正文。
- 游戏介绍正文采用“结构化字段 + 可编辑正文”的组合。
- 安装说明、游玩说明和注意事项优先写在每个 `ResourceRelease` 下。
- `ResourceRelease` 可以包含游戏本体、DLC、补丁、工具、MOD、存档、OST、设定集、攻略等资源类型。

## Consequences

好处：

- 支持多版本、多补丁、多资料包和多网盘分流。
- 能批量添加、替换、标记失效和筛选分流。
- 便于后续补档、投稿、审核、统计和搜索。
- 从 Galgame 扩展到 RPG、SLG、OST、ASMR、books 时不需要推翻核心结构。

代价：

- 后台发布流程比“写一篇文章”复杂，需要设计专门发布工作台。
- 前台详情页需要组织 `Work`、`ResourceRelease` 和 `DownloadMirror` 的读取模型。
- 资源类型和展示分组必须受控，否则容易资源混乱。

## References

- [领域模型设计](../design/DOMAIN_MODEL.md)
- [资源模型设计](../design/RESOURCE_MODEL.md)
- [后台发布工作流设计](../design/PUBLISHING_WORKFLOW.md)
