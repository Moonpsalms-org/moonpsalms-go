# 本地开发与测试指南

本文档说明 Moonpsalms-go 的本地环境配置、PostgreSQL 迁移、离线样本入库、双层测试体系及文档站构建流程。

## 1. 环境变量与本地配置

Go 二进制进程（`cmd/server`、`cmd/importer`）直接读取操作系统环境变量，代码内不自动加载 `.env`。

本地开发在仓库根目录参考 `.env.example` 创建 `.env`（已被 `.gitignore` 忽略），根目录 `justfile` 已启用 `set dotenv-load`，执行 `just` 命令时会自动向子进程注入环境变量：

```text
DATABASE_URL=postgres://root:REPLACE_WITH_LOCAL_PASSWORD@127.0.0.1:5432/moon?sslmode=disable
HTTP_ADDR=:8080
LOG_LEVEL=info
PUBLIC_MEDIA_BASE_URL=/media
ADMIN_ALLOWED_ORIGINS=http://localhost:3000,http://127.0.0.1:3000
SESSION_COOKIE_SECURE=true
TRUSTED_PROXIES=
```

- **凭据安全约束**：密码含特殊字符时需做 URL 编码；直接运行 `go run` 或使用 IDE 调试时通过 Shell 环境或运行配置挂载 `.env`，严禁将真实连接串或密钥写入命令行参数、代码、日志或版本库。
- **配置分层**：`cmd/importer` 与 `cmd/server migrate` 仅通过 `config.LoadBase()` 读取 `DATABASE_URL` 和 `LOG_LEVEL`（默认 `info`）；`cmd/server serve` 通过 `config.LoadServer()` 额外读取 `HTTP_ADDR`（默认 `:8080`）。
- **媒体公开地址**：`cmd/server serve` 可选读取 `PUBLIC_MEDIA_BASE_URL`，默认 `/media`，支持 `https://cdn.example.com/media` 等 HTTP/HTTPS URL 或 `/assets` 等站内路径前缀，去除首尾空白及末尾 `/`；不得包含凭据、查询串或片段，非法值会阻止服务启动。公开查询在 HTTP 层逐段转义存储键并拼接媒体 URL，配置此前缀时应确保部署环境已提供对应媒体托管地址。
- **后台允许源**：`ADMIN_ALLOWED_ORIGINS` 为逗号分隔的 HTTP/HTTPS Origin 列表，默认 `http://localhost:3000,http://127.0.0.1:3000`；每项仅含 `scheme://host[:port]`，不带末尾 `/`、路径、查询串、片段、凭据或通配符。全部后台写请求（含登录、登出）必须携带精确匹配的 `Origin`，测试客户端和命令行调用也需显式提供。
- **会话 Cookie 与代理**：`SESSION_COOKIE_SECURE` 仅接受 `true`/`false`，默认 `true`；本地纯 HTTP 联调时显式设为 `false`。`TRUSTED_PROXIES` 默认为空，仅接受真实反向代理的 IP/CIDR 列表；未配置时不采纳 `X-Forwarded-For` 等头，登录限速按连接来源 IP 计数，部署在代理后时需配置其实际地址。
- **对象存储**：`cmd/server serve` 与 `cmd/importer --sync-media=true` 启动时强制要求完整的对象存储配置：`S3_ENDPOINT` 为不含凭据、查询串与片段的 HTTP/HTTPS URL，`S3_BUCKET`、`S3_ACCESS_KEY_ID`、`S3_SECRET_ACCESS_KEY` 均必填，`S3_REGION` 默认 `auto`，`S3_USE_PATH_STYLE` 为 `true`/`false` 且默认 `false`；缺失或格式非法立即终止启动。`server migrate`、`server create-admin` 与默认纯数据库导入（`--sync-media=false`）仅加载基础配置，无需 S3 变量；程序不加载 AWS profile 文件，密钥仅由进程环境注入。
- **外部元数据辅助配置**：在线 `serve` 与 Node.js 离线采集可共用 `NEXTMOE_API_KEY`、`BANGUMI_ACCESS_TOKEN`、`VNDB_API_TOKEN` 和 `BANGUMI_USER_AGENT`。在线配置均去除首尾空白，令牌可全部留空，不阻止启动；`BANGUMI_USER_AGENT` 在线默认 `moonpsalms-go/0.1`。客户端按来源设置 Token / Bearer 认证，未配置凭据时以匿名请求尝试，上游权限不足会返回安全的错误；不得打印这些配置或将真实令牌写入日志、命令参数和版本库。

## 2. 本地 PostgreSQL 连接与迁移

本机默认开发库示例为 Docker 容器 `postgres18` 中的 `moon`（宿主端口 `127.0.0.1:5432`）。

### 执行数据库迁移

迁移由 `store.Migrate`（`stdlib.OpenDBFromPool` + `goose`）统一驱动，SQL 源文件位于 `db/migrations/` 并嵌入二进制：

```sh
just migrate
# 等价于：go run ./cmd/server migrate
```

若在尚未冻结的初始开发期原地修改过 `00001_init.sql` 且本地开发库无须保留旧表数据，可先重置 `public` schema 再重新迁移：

```sh
docker exec postgres18 psql -U root -d moon -c "DROP SCHEMA public CASCADE; CREATE SCHEMA public;"
just migrate
```

### 交互式连接数据库

```sh
# 容器内无密码 Unix socket
docker exec -it postgres18 psql -U root -d moon

# 宿主机交互输入密码（不在命令行暴露密码）
psql -h 127.0.0.1 -p 5432 -U root -d moon -W
```

修改 `db/migrations/` 或 `db/queries/` 后，必须重新生成 `internal/store/` 的 sqlc 代码并纳入同一提交：

```sh
just sqlc
```

### 更新 HTTP 契约与 DTO

HTTP 契约维护于 `api/openapi.yaml`（OpenAPI 3.0.3），修改后执行固定版本的生成器并将契约与生成结果纳入同一提交：

```sh
just api-generate
```

`api/oapi-codegen.yaml` 仅生成 `internal/httpapi` 中的 Go DTO，不生成路由或服务端桩代码；已启用可空类型与未引用模型保留，供后续 HTTP 契约扩展使用。不要手工编辑生成文件。`kin-openapi` 仅在测试中加载本地契约，校验实际响应的状态、响应头与 JSON，无须运行外部服务。

## 3. 导入样本与启动在线服务

### 离线 JSONL 幂等入库

```sh
# 默认导入 data/exports/mvp_sample_v2.jsonl
just import

# 指定其他 JSONL v1.0 文件
just import path/to/export.jsonl

# 已注入完整 S3 配置时，补齐或同步媒体候选（截图默认最多 8 张）
go run ./cmd/importer --file path/to/export.jsonl --sync-media --max-screenshots 8

# 媒体同步后尝试公开满足前提的草稿作品
go run ./cmd/importer --file path/to/export.jsonl --sync-media --auto-publish
```

- `--sync-media` 默认 `false`；启用后 `created`、`updated`、`unchanged` 行均尝试媒体同步。`--max-screenshots` 默认 8，0 表示不转存截图，负数报错；首次入库的作品与发布项为 `draft`。
- `--auto-publish` 默认 `false`，可独立启用；与 `--sync-media` 同时启用时，先完成媒体同步。仅对入库成功的 `created`、`updated`、`unchanged` 行执行，已有媒体也能直接参与校验，不额外要求 S3 配置。只自动公开满足前提的草稿及其有有效分流的草稿发布项，绝不重新公开已下架作品或发布项；前提不满足时，临时提升的发布项完整回滚为原状态。详细规则见[作品发布与离线自动发布](./architecture.md#作品发布与离线自动发布)。
- 标准输出打印缩进 JSON 报告（含 `total`、`created`、`updated`、`unchanged`、`skipped_tombstones`、`skipped_rows`、`failed`、`media_warnings`、`published` 与逐行 `details`）：
  - 作品聚合未变化，或变化全部被 `locked_fields` 拦截时，作品入库阶段保留原 `updated_at` 并计为 `unchanged`（`last_import_hash` 仍记录最新输入哈希）；后续媒体发生实际展示变更时，仍会推进父作品时间。
  - `skipped_tombstones` 按被跳过的墓碑实体计数，`skipped_rows` 仅统计因作品级墓碑整行跳过的记录。
  - 入库阶段普通单行校验或唯一冲突失败回滚该行事务并继续后续行，最终以非零退出码结束；收到 `SIGINT`/`SIGTERM` 取消或超时则立即中止，被中断行不计入 `failed`。
  - 媒体失败记录于每行 `media_warnings` 并累计汇总计数，不回滚已提交的作品或将其标为失败；媒体取消与超时会停止整个运行。按来源预检包含软删墓碑，已有或删除过的来源不会重新下载；单图限制、候选优先级与补偿边界见[媒体架构契约](./architecture.md#媒体事务与对象补偿)。
  - 自动发布逐行记录 `auto_publish`（`published`、`already_published`、`skipped_taken_down`、`not_ready`）及缺失项 `auto_publish_missing`；汇总 `published` 只统计本轮新公开数量。`not_ready` 不计失败；执行错误记录 `auto_publish: "failed"` 和行错误、计入 `failed` 并最终非零退出，入库状态及 `created` / `updated` / `unchanged` 计数仍保留，因此可与此类失败行重叠。自动发布取消或超时立即中止。
- 28 条样本基线连续导入两次后，库内应有 28 条作品、28 条资源发布项、28 条分流（含 8 条多卷）及 628 条外部引用，二次重跑应全部为 `unchanged`。

### 启动 HTTP 服务与健康检查

```sh
just dev
# 另开终端验证存活与数据库探活（可达返回 200，失败记录告警日志并返回 503）
curl --fail http://127.0.0.1:8080/healthz
# 公开作品分页列表与按 slug 查询详情（仅返回已公开且未软删的作品）
curl --fail 'http://127.0.0.1:8080/api/v1/works?page=1&page_size=20&channel=galgame'
curl --fail http://127.0.0.1:8080/api/v1/works/example-slug
```

服务收到 `SIGINT` 或 `SIGTERM` 后最多等待 10 秒完成活跃请求优雅退出。

### 初始化或重置管理员

通过运行环境注入 `DATABASE_URL`，再选择一种互斥密码来源：

```sh
# 从 stdin 读取单行密码，支持 LF/CRLF；可由受控管道提供输入
go run ./cmd/server create-admin --username admin --password-stdin

# 或通过 IDE/进程环境配置 ADMIN_PASSWORD 后执行，不在命令参数中写密码
go run ./cmd/server create-admin --username admin
```

`create-admin` 仅加载基础数据库与日志配置，不依赖 HTTP 配置；密码必须为 12～128 字节，用户名去除首尾空白后为 1～64 字符且不含空白或控制字符。命令不接受 `--password` 或位置密码参数；stdin 模式只取首行并移除末尾 CR/LF。重置操作会在同一事务中重新启用管理员并删除其全部旧会话，成功日志仅记录完成事件。

`POST /api/admin/session` 使用 `{username, password}` JSON 登录，成功返回 `{user, expires_at}` 并签发有效期 7 天的 HttpOnly Cookie；`DELETE /api/admin/session` 需携带该 Cookie 与允许的 Origin，成功撤销并返回 204。过期、禁用或被重置的会话返回 401 并清 Cookie，非管理员返回 403；登录每个客户端 IP 每分钟最多 10 次，超限返回 429 与 `Retry-After`，进程重启后限速窗口重置。

### 后台作品与下载管理

后台管理路径与字段定义见 `api/openapi.yaml` 和[后台作品聚合管理](./architecture.md#后台作品聚合管理)。先登录取得 Cookie，所有写请求同时携带允许的 `Origin`；新建作品和发布项均为草稿。后台列表支持 `publication_state`、`channel`、`content_rating`、字面量 `q` 及页码分页，详情返回全部未软删子项的管理状态。

三层 `PATCH` 请求最多 1 MiB：未传字段保留原值，可空文本和封面 ID 用 `null` 清空，数组用 `[]` 清空；非可空字段传 `null` 返回 400。实际改变的导入覆盖列自动加锁，`unlock_fields` 可解除对应实体的合法锁键；同次修改并解锁同一字段返回 400。排序请求为包含全部未软删子项且不重复的 `{ids: [...]}`。已公开作品的最后可用下载不能被停用、下架或删除，返回 `409 last_active_mirror`；清空或改绑无效封面返回 422。

`POST /api/admin/works/{id}/publish` 与 `POST /api/admin/works/{id}/takedown` 无请求体，均返回当前作品聚合。发布会检查基础信息、有效封面、已发布发布项及其有效分流，缺少任何前提返回 422 和全部有序 `missing` 项；手工发布前须先将相应发布项切为 `published`。下架保留首次公开时间及子项状态；重复发布或下架不刷新时间。两者均须携带管理员 Cookie 与允许的 Origin。

删除从未公开的作品会硬删聚合并在提交后尽力删除全部媒体对象（含墓碑）；曾公开作品仅软删，保留对象与记录。对象清理失败时，日志记录对象键供人工核查。

### 后台元数据辅助填空

`POST /api/admin/works/{id}/metadata-fill` 需要管理员 Cookie 和允许的 Origin，请求示例：

```json
{
  "source": "vndb",
  "external_id": "v12345",
  "apply": false
}
```

source 支持不区分大小写的 `vndb`、`bangumi`、`nextmoe`；VNDB ID 为 `v` 加无前导零的正整数，其余来源为无前导零的正整数。请求方不能指定上游 URL；服务依次确认作品存在、拉取一条详情、重新评估可填字段，默认仅预览。设为 `apply: true` 后，只填当前为空且未锁定的字段；管理员通过 PATCH 显式清空并锁定的字段会保留空值。

响应包含当前 `work`、归一化 `suggestion`、固定顺序的候选字段 `candidate_fields`、实际填充字段 `filled_fields` 与跳过原因 `skipped_fields`。`applied` 仅在至少一个字段实际落库时为 true；预览和无变化请求不写库、不刷新时间。填充记录外部来源、不增加人工锁；`content_rating` 仅供审阅，修改分级须使用 PATCH。详细不变量见[外部元数据辅助填空](./architecture.md#外部元数据辅助填空)。

未配置令牌也可启动服务并尝试匿名详情查询；上游权限不足返回泛化的 502，限速返回 503，条目或目标作品不存在返回 404。请求最多等待 15 秒，响应体上限 2 MiB，不跟随重定向；服务不输出令牌、原始上游响应或网络错误详情。无需为该能力建立本地缓存表或运行离线搜索。

### 后台媒体联调

媒体上传、更新与软删均携带管理员 Cookie 和允许的 Origin。上传使用 `multipart/form-data`：`file` 必填，`role` 为 `cover` / `banner` / `screenshot` / `body`，可选 `safety_level` 默认 `unrated`，`set_as_cover=true` 仅允许封面角色；服务忽略文件名和上传 MIME，以实际图片识别结果命名对象。文件最大 15 MiB，宽高不超过 10000、总像素不超过 4000 万；支持 JPEG/PNG/GIF 和基于 RIFF 块头校验的 WebP。

`PATCH /api/admin/media/{id}` 接收 `safety_level`、`sort_order`、`set_as_cover: true` JSON；`DELETE /api/admin/media/{id}` 保留对象和来源墓碑，仅软删记录。已公开作品当前封面禁止删除，返回 422 与 `missing: ["cover"]`；需先替换封面或下架作品。对象上传成功但登记结果未决时，日志中的 `storage_key` 用于核查；查库失败时对象会保留，不应直接按失败请求批量删对象。

## 4. 测试体系与静态检查

仓库严格区分两层 Go 测试，日常提交前须通过 `just check` 及对应测试：

```sh
just check             # gofmt 严格格式检查 + go vet（含 integration 构建标签）
just test              # 纯单元测试（go test ./... -count=1）
just test-race         # 带竞态检测的单元测试（涉及并发、连接池、HTTP 中间件时必跑）
just test-integration  # PostgreSQL 跨层集成测试
just build             # 编译 bin/server 与 bin/importer
```

- **纯单元测试（包内 `*_test.go`）**：零外部依赖，不连数据库，不依赖 `.gitignore` 忽略的 `data/` 文件（解析金样使用版本化的 `internal/importer/testdata/golden_v1.jsonl`），新克隆仓库可直接通过。
- **PostgreSQL 集成测试（`test/integration/`，`//go:build integration`）**：通过环境变量 `DATABASE_URL` 连接任意可用的测试 PostgreSQL 实例（不绑定特定数据库名）。每个测试用例自动创建独立的 `import_test_<pid>_<ns>` 临时 schema，通过连接级 `search_path` 执行与生产一致的 `store.Migrate` 全量 `goose` 迁移，并在用例结束时 `DROP SCHEMA ... CASCADE` 自动清理，不会污染 `public` schema 中的本地联调数据。
- **Node.js 暂存管道验证**：修改 `scripts/staging/` 下脚本时，运行对应验证脚本（如 `node scripts/staging/test-units-idempotency.mjs`、`node scripts/staging/test-pipeline-e2e.mjs`）。
- **远端持续集成（`.github/workflows/ci.yml`）**：在推送 `main`、发起 PR 或手动触发时并行执行两项检查——Go 检查（挂载临时 PostgreSQL 18 容器，依次执行 `just check`、`just sqlc` 与 `just api-generate` 生成代码零漂移校验、`just test-race`、`just test-integration` 与 `just build`）及文档/脚本检查（`scripts/` 下 `.mjs` 语法检查与 `just docs::build`）。

## 5. 文档站预览与构建

文档站基于 VitePress 构建，修改 `docs/` 下任意文档、相对链接或导航配置后，必须校验静态构建零断链通过：

```sh
just docs::dev      # 本地热重载预览
just docs::build    # 静态构建与死链校验
just docs::preview  # 预览构建产物
```
