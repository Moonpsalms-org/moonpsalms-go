# ADR-005: 使用 ExternalSourceRef 记录外部来源引用

## Status

Accepted

## Context

`Work` 需要关联 VNDB、Steam、DLsite、2DFan、Bangumi 等外部来源。未来 `ResourceRelease`、制作方、人员、媒体等实体也可能需要关联外部 ID。

如果把外部 ID 直接作为固定字段放在 `Work` 上，例如 `vndb_id`、`steam_id`、`dlsite_id`、`bangumi_id`、`2dfan_id`，会带来问题：

- 来源增加时不断扩展 `Work` 字段。
- 同一来源可能存在多个相关页面或地区版本。
- 该机制无法复用于 `ResourceRelease`、人员、制作方、媒体等实体。
- 外部 ID 映射会和字段来源记录混淆。

## Decision

使用 `ExternalSourceRef` 这一类概念记录站内实体和外部站点条目之间的对应关系。

示例：

```text
Work 1001 -> VNDB v562
Work 1001 -> Steam app 2550000
Work 1001 -> Bangumi subject 123456
```

边界：

- `ExternalSourceRef` 解决的是“站内对象对应外部哪个对象”的问题。
- 字段来源记录 / 导入记录解决的是“这个字段值从哪里来、哪次导入来、后来是否被人工改过”的问题。

最终代码命名仍可后续调整，但该类模型已接受。

## Consequences

好处：

- 避免外部 ID 固定列无限膨胀。
- 支持一个站内对象关联多个外部来源。
- 可复用于 `Work`、`ResourceRelease`、制作方、人员、媒体等实体。
- 为后续外部导入、同步、冲突处理和来源追踪打基础。

代价：

- 查询外部 ID 时需要通过引用表，而不是直接读 `Work` 固定字段。
- 后台导入和编辑界面需要展示和管理外部来源引用。
- 需要和字段来源记录、导入批次记录保持边界清晰。

## References

- [外部元数据导入设计](../design/METADATA_IMPORT.md)
- [领域模型设计](../design/DOMAIN_MODEL.md)
