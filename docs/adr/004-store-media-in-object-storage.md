# ADR-004: 使用对象存储托管媒体资源

## Status

Accepted

## Context

站点需要管理封面、图库、正文图片等媒体。媒体来源可能包括 VNDB、Steam、DLsite、Bangumi、2DFan、官网或本地上传。

不希望长期引用外站远程资源，原因包括：

- 外站图片可能失效或被替换。
- 外链可能带来访问速度和防盗链问题。
- 难以统一做 NSFW 遮罩、尺寸处理、缓存和清理。
- 站点无法掌握自己的内容资产。

曾讨论过“浏览器上传到应用服务器临时目录，发布时再上传到 S3”的方式。该方式可用，但会增加应用服务器磁盘、带宽和多实例部署复杂度。

## Decision

媒体全部转存至本站 S3 / 对象存储，不长期引用外站远程资源。

主流程：

```text
创建 Work 草稿
  -> 创建 MediaAsset 记录
  -> 生成 object key
  -> 后端签发上传凭证或上传 URL
  -> 浏览器直接上传到对象存储
  -> 后端确认对象存在
  -> MediaAsset 标记为 uploaded_staged
  -> 发布时被引用媒体标记为 active
```

对象 key 从一开始就带上 `work_id` 和 `media_asset_id`，例如：

```text
works/{work_id}/media/{media_asset_id}/original.{ext}
works/{work_id}/media/{media_asset_id}/preview.{ext}
```

“临时 / 正式”作为数据库中的 `MediaAsset` 生命周期，而不是依赖 S3 路径搬迁。

应用服务器本地暂存只作为特殊导入、兼容或故障 fallback。

## Consequences

好处：

- 应用服务器不承担主要文件中转盘和上传带宽。
- 媒体从草稿阶段就有明确归属和可追踪生命周期。
- 发布时不需要 S3 copy + delete 来“转正”。
- 便于统一 NSFW 分级、遮罩、清理和对账。

代价：

- 需要实现对象存储上传凭证、上传确认、清理任务和对账任务。
- 正文、封面、图库需要引用 `MediaAsset`，不能只保存裸对象 URL。
- 未完成 multipart upload、孤儿对象和历史版本引用需要额外治理。

## References

- [媒体资源设计](../design/MEDIA_ASSET.md)
