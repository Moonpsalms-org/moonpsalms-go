# 待实现后端切片规格

> 本文档仅保留 MVP 范围内尚未落地的元数据辅助模块与端点，范围见 [MVP 施工规范](./mvp-scope.md)。已落地结构与业务不变量见[后端架构现状](../architecture.md)；对应能力落地时，将长期契约迁入架构文档并剪除本页条目。

## 1. 元数据辅助模块

| 待建包 | 目标职责 | 边界禁令 |
| :--- | :--- | :--- |
| `internal/metadata` | 后台按指定 VNDB / Bangumi / NextMoe ID 拉取单条详情，辅助填充空白字段 | 不写数据库；不重复实现离线批量搜索与 API 缓存 |

该模块遵守 `httpapi` → 业务层 → `store` / `objstore` 的单向依赖边界；作品持久化仍由 `works` 执行。

## 2. 待建 HTTP 端点

| 路径 | 用途 | 鉴权 |
| :--- | :--- | :--- |
| `POST /api/admin/works/:id/metadata-fill` | 按外部 ID 拉取单条元数据建议或填充空白字段 | 管理员会话与允许的 Origin |
