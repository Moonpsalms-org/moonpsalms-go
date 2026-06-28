# ADR-003: 使用分离的状态维度

## Status

Accepted

## Context

在讨论 `Work`、`ResourceRelease` 和 `DownloadMirror` 状态时，曾考虑使用 `hidden`、`archived`、`removed`、`unavailable` 等状态。

这些状态语义高度重叠：

- `hidden` 可能表示不公开、不进列表、不进搜索、不进 sitemap、管理员隐藏等多种含义。
- `archived` 容易混淆为公开归档、停止维护或后台封存。
- `removed` 更像删除操作或数据保留结果，而不是业务生命周期。
- “补档中 / 暂不可用”不应和“是否发布展示”混在同一个状态里。

如果所有实体都使用一个笼统的 `status` 字段，会导致每个对象都有一套状态方言，长期维护困难。

## Decision

采用“统一状态维度，不强行统一所有状态值”的原则。

状态维度拆分为：

```text
publication_state
  发布 / 展示生命周期。

availability_state 或 availability override
  资源或分流当前是否可用。

deleted_at / recycle bin
  删除和数据保留策略。
```

`Work` 第一版发布状态：

```text
draft
published
taken_down
```

`ResourceRelease` 第一版发布状态：

```text
draft
published
taken_down
```

`DownloadMirror` 第一版可用状态：

```text
active
broken
disabled
```

删除不进入业务状态，作为独立数据操作处理。

## Consequences

好处：

- 发布状态、可用性和删除策略边界清楚。
- `Work` 和 `ResourceRelease` 共享发布状态维度，但 `DownloadMirror` 不被强行套入草稿 / 发布 / 下架模型。
- “补档中 / 暂不可用”可以表达为资源仍公开展示，但当前不可下载。
- 能拦截导致公开作品失去最后一条可用资源的操作，而不是隐式改变 `Work` 状态。

代价：

- 实现时需要推导“资源是否可用”，不能只看单一状态字段。
- 后台表单需要明确区分发布状态、可用性覆盖和删除操作。
- 查询和缓存时需要封装统一的可用性判断逻辑。

## References

- [领域模型设计](../design/DOMAIN_MODEL.md)
- [资源模型设计](../design/RESOURCE_MODEL.md)
