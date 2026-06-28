# 媒体资源设计

本文档定义图片等媒体文件的上传、对象存储路径、生命周期、清理规则和 NSFW 分级。当前阶段不考虑视频 PV。

## 核心原则

- 媒体全部转存至本站 S3 / 对象存储，不长期引用外站远程资源。
- 外部来源只作为导入入口。
- 推荐直接上传到对象存储，不以应用服务器本地临时目录作为主流程。
- 应用服务器本地暂存只作为特殊导入、兼容或故障 fallback。
- 清理任务以数据库记录为事实来源，不能只扫描对象存储路径猜测某个文件是否能删。

## 上传路径

由于上传媒体前已经创建 `Work` 草稿，因此对象 key 可以从一开始就带上 `work_id` 和 `media_asset_id`。

推荐把“临时 / 正式”作为数据库中的 `MediaAsset` 生命周期，而不是依赖 S3 路径搬迁。

对象存储里可以直接使用接近最终形态的 key，发布时只更新数据库引用状态，避免 S3 copy + delete。

候选对象 key：

```text
works/{work_id}/media/{media_asset_id}/original.{ext}
works/{work_id}/media/{media_asset_id}/preview.{ext}
```

## 本地图片上传流程

```text
后台创建 MediaAsset 记录
  -> 生成 object key
  -> 后端签发上传凭证或上传 URL
  -> 浏览器直接上传到对象存储
  -> 浏览器通知后端上传完成
  -> 后端确认对象存在、大小、类型、ETag 或 checksum
  -> MediaAsset 标记为 uploaded_staged
```

## 外部图片导入流程

```text
选择外部图片
  -> 后端创建 MediaAsset 记录
  -> 后端抓取远程图片
  -> 写入同一套对象存储路径
  -> MediaAsset 标记为 uploaded_staged
```

导入媒体和本地上传媒体后续走同一套清理逻辑。

## 引用规则

- 正文、封面、图库不要直接保存裸对象 URL，应尽量引用 `MediaAsset`。
- 封面引用一个媒体 ID。
- 正文图片也应能追踪到媒体 ID 或受控资源引用。
- 发布 `Work` 时，所有被封面、图库或正文引用的媒体标记为正式使用。
- 未被引用的草稿媒体继续保留一段宽限期，然后进入清理队列。

## 媒体生命周期

```text
pending_upload
  已创建 MediaAsset 记录，但文件尚未上传完成。

uploaded_staged
  文件已经在对象存储中，但仍属于草稿 / 未正式引用状态。

active
  文件被已发布或仍需保留的 Work 正式引用。

orphaned
  文件不再被当前 Work 内容引用，等待宽限期清理。

deleting
  已进入删除任务，正在删除对象存储文件。

deleted
  对象存储文件已删除，数据库保留删除记录或 tombstone。
```

## 清理规则

- `pending_upload` 超过一定时间仍未完成上传，标记为失败或直接清理记录。
- 若使用 multipart upload，需要中止未完成的 multipart upload。
- `uploaded_staged` 如果没有被 `Work` 封面、图库或正文引用，并且超过草稿宽限期，则删除对象存储文件并标记为 deleted。
- `draft Work` 被硬删除时，其未正式使用的媒体应进入清理队列。
- 已发布 `Work` 被软删除或下架时，不应立即删除 active 媒体。
- 只有永久删除或明确清理历史数据时才删除 active 媒体。
- 已发布内容中替换掉的旧图片，不应立即删除。应先标记为 orphaned，经过宽限期后再清理，避免误删和编辑回滚问题。
- 如果后续实现正文 / wiki 版本控制，旧版本仍引用的媒体不能清理。
- 媒体是否可删应以“是否仍被任何需要保留的版本引用”为准。

## 对象存储生命周期兜底

可以额外配置对象存储生命周期规则作为兜底，例如清理专用临时前缀、隐藏文件或超期对象。

但不能只依赖对象存储生命周期来判断业务引用。

需要定期做对账任务：

- 以 `MediaAsset` 表和对象存储列表互相校验。
- 发现数据库无引用但对象仍存在的泄漏文件。
- 发现数据库记录存在但对象丢失的异常。

## 图片分级

`Work` 的 NSFW 判断和图片自身分级应分开。

当前阶段：

- 图片除了封面就是图库。
- 不考虑视频 PV。
- 每张图片都应有自己的 NSFW / 安全分级，用于前台遮罩。

图片分级候选：

```text
safe
suggestive
explicit
unknown
```

前台可以参考 TouchGal 一类站点的图片遮罩体验：敏感图默认遮罩，用户主动操作后查看。

## S3 / B2 上传参考

- 如果实现 S3 兼容对象存储上传，优先考虑 Backblaze B2 兼容 S3 的对象存储场景。
- Backblaze B2 官方 API 文档中，S3 兼容 multipart upload 包含 initiate multipart upload、upload part、complete multipart upload 等流程，适合大文件上传管线设计时参考。
- 需要特别关注 endpoint、region、bucket、object key、multipart upload id、分片重试、完成 / 中止上传、上传状态持久化等问题。
- Cloudreve V3 的 B2 上传实现可作为工程参考。它是目前观察到的除 rclone 外较稳定的 B2 GUI 上传实现之一。
- 参考 Cloudreve V3 时只参考上传流程、错误处理、分片策略和兼容性处理思路，不直接复制代码。
