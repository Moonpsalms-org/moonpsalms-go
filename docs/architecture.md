# 后端架构现状

> 本文档仅记录仓库**当前已落地运行**的 Go 代码拓扑、包依赖护栏、数据库约束意图与离线导入契约。
> MVP 后端全部切片已落地，产品边界与上线验收仍见 [MVP 施工规范](./roadmap/mvp-scope.md)，历史选型背景见 [ADR 目录](./adr/index.md)。

Moonpsalms-go 后端采用单一 Go module 下的模块化单体架构（Go + Gin + sqlc + pgx + PostgreSQL），编译为在线服务 `cmd/server` 与离线入库工具 `cmd/importer` 两个独立二进制入口，配合 Node.js 离线暂存管道（见[离线导入暂存管道](./staging-pipeline.md)）运行。

## 1. 代码地图（已落地包级结构）

包内具体职责与接口调用前提由各包 `doc.go` 及导出类型注释维护，系统级结构按包边界划分如下：

```text
moonpsalms-go/
├── cmd/
│   ├── server/           # 服务入口：serve（HTTP）/ migrate（迁移）/ create-admin（管理员初始化与重置）
│   └── importer/         # 离线入口：读取版本化 JSONL v1.0 幂等写入主库
├── internal/
│   ├── works/            # 作品业务层（公开只读查询与作品/资源写入口：跨表事务、字段锁与派生规则）
│   ├── auth/             # 单站长密码哈希、账号初始化/重置与 PostgreSQL 会话校验、创建、撤销
│   ├── media/            # 图片校验、安全抓图、对象上传及补偿；调用 works 媒体事务
│   ├── objstore/         # 显式配置的 S3 兼容 Put/Delete 适配器
│   ├── metadata/         # 固定上游单条详情客户端，只生成归一化建议，不访问持久化
│   ├── importer/         # JSONL v1.0 严格解码、跨语言 canonical SHA-256 校验与流式调度（含 testdata/ 金样）
│   ├── httpapi/          # Gin HTTP 接入层（公开作品查询、OpenAPI DTO、请求 ID、日志、严格 JSON 解码与错误映射）
│   ├── store/            # 数据访问层（sqlc 生成代码 + pgxpool 脱敏建连、WithTx 事务封装、goose 迁移执行器）
│   └── config/           # 环境变量分层加载与 slog JSON 日志初始化
├── api/                  # OpenAPI 3.0.3 契约与 models-only 生成配置
├── db/
│   ├── migrations/       # 嵌入二进制的 goose 版本化 SQL 迁移（00001_init.sql）
│   └── queries/          # 按表拆分的 sqlc 查询源文件
├── test/integration/     # 隔离临时 schema 的跨层 PostgreSQL 集成测试（//go:build integration）
└── scripts/              # Node.js OpenList 预处理、暂存库审核与 JSONL 导出脚本
```

## 2. 包依赖与运行期护栏

```mermaid
flowchart TD
    CmdServer["cmd/server"] --> HTTPAPI["internal/httpapi"]
    CmdServer --> Config["internal/config"]
    CmdServer --> Store["internal/store"]
    CmdServer --> Works["internal/works"]
    CmdServer --> Auth["internal/auth"]
    CmdServer --> Media["internal/media"]
    CmdServer --> Objstore["internal/objstore"]
    CmdServer --> Metadata["internal/metadata"]

    CmdImporter["cmd/importer"] --> Importer["internal/importer"]
    CmdImporter --> Works
    CmdImporter --> Config
    CmdImporter --> Store
    CmdImporter --> Media
    CmdImporter --> Objstore

    Importer --> Works
    Importer --> Media
    HTTPAPI --> Works
    HTTPAPI --> Auth
    HTTPAPI --> Media
    HTTPAPI --> Metadata
    Metadata --> ExternalAPI["VNDB / Bangumi / NextMoe"]
    Media --> Works
    Media --> Objstore
    Auth --> Store
    Works --> Store
    Store --> Migrations["db/migrations"]
```

### 架构不变量

1. **严格单向依赖**：传输与入口层（`httpapi`、`importer`）→ 业务层（`works`）→ 数据层（`store`）。`cmd/server` 不引用 `internal/importer`，离线导入逻辑不打入在线服务运行路径。
2. **传输层隔离**：`*gin.Context` 严格停留在 `internal/httpapi`；业务层方法首参固定为 `context.Context`，不感知 HTTP 状态码或 CLI 参数。
3. **写路径与事务收口**：作品、资源及媒体记录写入集中在 `internal/works`，账号与会话写入集中在 `internal/auth`；`media` 仅负责事务外图片与对象 I/O，调用 `works` 执行媒体事务，不形成循环依赖或嵌套事务。`httpapi` 与 `importer` 不直接调用 `store`，跨表写入统一通过 `store.WithTx` 在同一数据库事务内完成。
4. **显式装配与按需小接口**：配置、日志、连接池与业务服务均在 `cmd/*/main.go` 显式构造注入，无包级可变业务状态、无 `init()` 驱动注册副作用、无 DI 框架；仅在消费方需要解耦边界时定义最小接口。
5. **错误链与凭据安全边界**：
   - 连接池初始化（`internal/store`）对畸形 `DATABASE_URL` 解析错误执行完全脱敏；建连与探活失败时剥离持有连接配置的驱动错误外壳并屏蔽密码文本，同时保留底层根因供 `errors.Is` / `errors.As` 判断。
   - 本地文件读取、JSONL 解码与事务内 SQL 错误均通过 `%w` 保留完整错误链。
6. **HTTP 超时与恢复契约**：
   - `cmd/server` 显式配置请求头读取（5s）、请求体读取（15s）、响应写入（30s）与空闲连接（60s）超时，停机时提供 10s 优雅退出与强制关闭兜底。
   - HTTP 恢复中间件（`internal/httpapi`）对 `http.ErrAbortHandler` 原样重抛交还标准库处理；响应流已开始写出后发生 panic 时仅记录堆栈并中止连接，不拼入残缺 500 JSON。

生产包依赖门禁随 `just test` 运行：单次 `go list` 只检查生产代码的直接与传递依赖，不将测试导入纳入限制。除上述在线入口隔离外，业务层与存储层（`works`、`auth`、`media`、`objstore`、`metadata`）禁止传递依赖 Gin 或 `httpapi`；`works`、`store` 禁止直接导入 `net/http`，`httpapi`、`importer` 禁止直接导入 `store`。`metadata` 仅用标准库，额外禁止直接或传递依赖 `store`、`objstore`，归一化建议由 HTTP 层转换后交给 `works` 持久化。

### HTTP 契约与错误边界

- `api/openapi.yaml` 是 HTTP 线格式的唯一事实源，描述健康检查、公开查询、管理员会话及后台作品、资源、分流与媒体管理的请求和响应；`just api-generate` 使用固定版本的 `oapi-codegen`，仅向 `internal/httpapi` 生成 DTO，不生成服务端路由。CI 同时检查 OpenAPI 与 sqlc 生成代码零漂移，测试通过 `kin-openapi` 校验实际成功与错误响应。
- 内容实体 ID 在 HTTP 路径、请求体和响应 JSON 中均为正十进制 `int64` 字符串，范围为 `1..9223372036854775807`，不接受前导零、正负号或首尾空白，避免 JavaScript 数值精度损失。后台管理与媒体端点对非法 ID 返回 400；元数据填空端点对非法作品 ID 返回 404。账号与会话继续使用 UUID。
- 最外层请求 ID 中间件仅采纳长度为 1～64 且字符属于 `[A-Za-z0-9._-]` 的 `X-Request-Id`，否则使用标准库安全随机源生成 16 字节并编码为 32 位十六进制 ID。ID 写入响应头与请求上下文，请求日志、panic 日志、错误日志及探活告警均包含 `request_id`。
- `/healthz` 保持 `200 {"status":"ok"}` 与 `503 {"status":"unavailable"}`；其他错误使用统一模型，必填 `code`、`message`、`request_id`，可选字段级错误 `fields` 与发布缺失项 `missing`。未知路由返回 `404 not_found`，响应开始前的 panic 返回 `500 internal_error`。
- `httpapi.WriteError` 将包装后的 `works.ErrNotFound` 映射为 `404 not_found`，将 `works.ErrConflict` 映射为 `409 conflict`、`works.ErrLastActiveMirror` 映射为 `409 last_active_mirror`，将参数校验（含 `works.ValidationError`）与 JSON 解码错误映射为带字段说明的 `400 invalid_request`；未分类错误记录一次关联请求 ID 的错误日志并返回通用 `500 internal_error`，客户端不接收内部错误详情。尚未落地的业务错误在对应模块实现时接入。
- 严格 JSON 解码由处理器显式指定正数请求体上限，拒绝未知结构体字段与首个 JSON 值后的额外内容；尾随空白也计入总字节数限制，解码错误交由集中错误映射返回 400。

### 后台作品聚合管理

后台作品、资源发布项和下载分流经 `httpapi.AdminCatalog` 调用 `works.Service`，全部要求管理员会话，写方法同时要求允许的 Origin。

| 端点 | 行为 |
| :--- | :--- |
| `GET/POST /api/admin/works`、`GET/PATCH/DELETE /api/admin/works/{id}` | 列表、创建草稿、聚合详情、编辑与删除 |
| `POST /api/admin/works/{id}/publish`、`POST /api/admin/works/{id}/takedown` | 完整性校验后发布、保留历史下架 |
| `POST /api/admin/works/{id}/metadata-fill` | 预览外部建议或填充空白且未锁定的字段 |
| `POST /api/admin/works/{id}/releases`、`PATCH/DELETE /api/admin/releases/{id}` | 资源发布项创建、编辑、状态切换与删除 |
| `PUT /api/admin/works/{id}/releases/order` | 全量发布项排序 |
| `POST /api/admin/releases/{id}/mirrors`、`PATCH/DELETE /api/admin/mirrors/{id}` | 下载分流创建、编辑、可用状态切换与删除 |
| `PUT /api/admin/releases/{id}/mirrors/order` | 全量分流排序 |

- **读取与写锁**：后台列表排除已软删作品，支持状态、频道、内容分级、字面量标题/别名关键词和每页 1～50 项的页码分页，按 `updated_at DESC, id DESC` 排序。列表计数与分页、详情均使用只读 `REPEATABLE READ` 快照；详情包含未软删媒体、全状态未软删发布项及分流、字段锁、字段来源和外部引用。现有作品及子项的全部在线写事务先 `FOR UPDATE` 锁未软删的父作品，再重新读取并操作子表；新建作品直接插入草稿。子项实际变化和排序变化在同一事务推进父作品 `updated_at`。
- **三态边界**：OpenAPI 的 `nullable.Nullable` 只存在于 `httpapi`，转换为 `works.PatchField[T]` 后进入领域层；请求上限为 1 MiB，拒绝未知字段、额外 JSON 值和非可空字段的 `null`。字段未传保留原值；可空标量 `null` 清为 SQL `NULL`；非空标量、枚举、布尔与数组的 `null` 返回 400；数组 `[]` 合法清空，响应数组统一为 `[]`。必填标题和 slug 的空白值返回 400，可选文本的空白值正规化为 `NULL`，`false` 和 `0` 保留其有效零值语义。
- **实际变化与字段锁**：正规化后与库内相同的值不写库、不加锁、不推进时间；JSON 数组按解码后的内容比较。仅实际改变的可导入覆盖列加入字段锁（`locked_fields`）；各实体合法锁键由 `works` 定义。`unlock_fields` 只接受对应实体的合法键，仅实际移除锁时写入；同一请求改变并解锁同一字段返回 400。仅解除不存在的锁属于无变化操作。分流的 `url` 与 `files` 共用 `endpoints` 锁：合并后严格校验单链与连续分卷文件清单互斥，并在一条 SQL 中同时写入两列。下载 URL 仅允许无凭据、无片段且不带敏感参数的 HTTP/HTTPS 地址。
- **分流来源身份**：导入分流（`source_key IS NOT NULL`）以 `(provider, source_key)` 保持稳定导入身份，禁止实际修改 `provider`，返回带 `fields.provider` 说明的 `400 invalid_request`，防止重跑导入绕过原行字段锁或软删墓碑。相同正规化值仍为无变化操作；手工分流（`source_key IS NULL`）允许修改 `provider`。
- **排序**：`ids` 必须恰好覆盖当前全部未软删子项，每个内容实体 ID 仅出现一次；按传入顺序写入 `sort_order`，顺序相同不刷新子项或父作品时间。
- **作品删除**：按首次公开时间（`published_at`）判定历史。曾公开作品无论当前状态均仅软删并保留媒体与对象。从未公开作品先锁父行，暂存全部媒体（包含软删墓碑）的对象键，清空封面引用，删除作品及其发布项的外部引用，再依靠外键级联硬删聚合；确认提交成功后才用每个对象独立的 5 秒上下文尽力清理。`works.ObjectDeleter` 由在线入口显式注入，未注入（如纯单测）或删除失败时记录对象键告警，数据库删除保持提交。
- **子项删除**：曾公开或具有导入身份的发布项软删保留墓碑；纯手工未公开发布项先清理其外部引用再硬删。导入分流软删，手工分流硬删；导入重跑仍跳过墓碑。发布项首次切为 `published` 时用 `COALESCE` 记录首次公开时间，后续状态切换保留历史。
- **公开完整性**：已公开作品清空封面或改绑其他作品、已软删媒体时返回 `422 publish_requirements_not_met` 与 `missing: ["cover"]`。下架或删除发布项、停用或删除分流后，若作品不再具有未软删已发布发布项下的未软删 `active` 分流，事务回滚并返回 `409 last_active_mirror`；草稿发布项下的分流不计入可用数。根锁使并发删除或停用同样遵守守卫，要求管理员先补充替代下载或下架作品。

### 外部元数据辅助填空

- **职责与装配**：`metadata.Client` 仅按指定 ID 拉取一条 VNDB、Bangumi 或 NextMoe 详情，使用标准库，不写数据库或对象存储，不复制离线搜索与 `api_cache`。`cmd/server` 显式构造客户端，经 `httpapi.MetadataFetcher` 注入；HTTP 层先验证作品 ID 与请求字段、确认目标作品存在，再拉取建议，网络调用完成后才进入 `works.FillWorkMetadata`，不会持数据库写锁发起外部请求。
- **固定上游与资源边界**：source 不区分大小写；VNDB ID 仅允许 `v` 加无前导零的正整数，Bangumi 和 NextMoe ID 仅允许无前导零的正整数。默认上游分别为 `https://api.vndb.org`、`https://api.bgm.tv`、`https://api.nextmoe.dev`；基础 URL 覆盖仅为受信任的构造选项，HTTP 请求方不能指定 URL。禁止自动重定向，单次请求默认最多 15 秒并服从调用方取消与截止时间，成功响应体最多 2 MiB。
- **标题与简介归一化**：VNDB 标题优先简体中文、日文、主标题和回退标题；Bangumi 优先中文名，仅在上游明确给出 `nsfw` 布尔值时建议分级。NextMoe 排除机器翻译标题，将中文 ` | ` 拼接标题的首段作为标题、余段纳入别名，并回收无语言且非机翻的非 OST、Soundtrack、Artbook、Fanbook、Drama CD、Vocal Collection / Album 别名。别名补充罗马数字 `Ⅰ`～`Ⅻ` 的 ASCII 变体，按弯直单引号与波浪号归一化键去重、排除主标题等价项并排序。三源简介统一解码 HTML 实体、剥离常见 BBCode 与 `[From ...]` 尾注、还原 Markdown 反斜杠转义并规范化不换行空格与换行。NextMoe 同语言简介优先非机翻；日文简介按空行分段，整段无假名、至少含 15 个汉字，且含至少 2 个简体特征字（含「与」「两」）或至少 3 个常见中文虚词（「的」「了」「是」「在」「与」）时，整段移出日文；缺少非机翻简体中文简介时，将非机翻日文条目中移出的中文补入 `zh-Hans`，其余段落保留日文归属，各段以空行重新连接。
- **会社与链接质量**：会社角色（`Company.role`）仅为 `developer` / `publisher`。NextMoe 优先采用非空归属角色（`attribution_role`），否则采用会社类型（`company_kind`），仅精确 `publisher` 归为发行商，其余归为开发商；相同名称与角色保序去重。存在其他会社记录时，剔除以发行商角色挂名的 DLsite、FANZA、FANZA GAMES、DMM、DMM.com、Steam 纯商店记录；仅有此类记录时保留。链接仅接受安全 HTTP/HTTPS 地址并剥离敏感查询参数，过滤 ErogameScape、HowLongToBeat、Wikidata、Wikipedia、Kungal、`*.hp.infoseek.co.jp` 与根路径 `patch.moe`。链接清除末尾索引页和非根路径尾斜杠，按转为小写并去除前导 `www.` 的主机、规范化路径及查询串组成比较键去重，协议不参与比较键，并按站点自动补充中文展示标签；存储地址保留协议与 `www.`。站点专属标签优先，默认官网链接的体验版、下载与补丁路径或匹配的原始 `#trial` 片段映射为「体验版 / 补丁」，命中片段规则的链接先剥离片段再输出。业务填空边界使用同一 URL 比较规则再次去重并保留标签。
- **凭据**：三种令牌均为可选配置，空值不阻止服务启动；上游响应中的已配置凭据值在返回建议前脱敏，原始响应体和网络错误详情不进入日志或错误响应。
- **只填空与字段锁**：按 `title`、`titles`、`aliases`、`intros`、`release_date`、`companies`、`official_links` 的固定顺序评估；主标题仅纯空白时可填，数组仅长度为零时可填，发售日期仅 NULL 或纯空白时可填。字段锁（`locked_fields`）优先于空白判断，已锁定的显式清空字段仍跳过；其余跳过原因依次为已有内容（`present`）和空建议（`empty_suggestion`）。`content_rating` 非空且永不由此路径改写，上游分级仅保留在建议中供管理员通过 PATCH 审阅修改。
- **预览、应用与来源**：`apply` 默认 false，预览用只读快照返回当前作品和 `candidate_fields`，`filled_fields` 为空。应用在单个事务中先锁未软删父作品，再按当前值重新评估，只填实际候选字段；仅为已填字段写入来源记录（`field_provenance`）字符串，保留其他键，链接标记 `origin: "import"`，绝不增加或移除人工字段锁。没有实际填充时不执行 UPDATE、不刷新 `updated_at`；`applied` 仅在至少一个字段实际落库时为 true，成功应用时 `candidate_fields` 与 `filled_fields` 对齐。
- **HTTP 与错误**：端点要求管理员会话和允许的 Origin，严格拒绝未知 JSON 字段及非可空字段的 null。非法作品 ID、缺失或软删作品返回 404；非法 source / external_id 返回带字段说明的 400。上游 404 或 VNDB 空结果返回 404，上游 429 或未注入客户端返回 `503 service_unavailable`；上游认证失败、网络与协议异常返回安全泛化的 `502 bad_gateway`，不返回上游凭据、原始响应或错误详情。

### 作品发布与离线自动发布

- **手工发布**：`PublishWork` 在单个 `store.WithTx` 事务内先锁未软删作品，再收集全部发布缺失项，顺序固定为 `title`、`channel`、`content_rating`、`cover`、`published_release`、`active_mirror`。标题须非纯空白，频道和内容分级须为合法枚举；封面必须存在、未软删且归属该作品；至少有一条未软删已发布发布项，且此类发布项下至少有一条未软删 `active` 分流。没有已发布发布项时，同时报告 `published_release` 与 `active_mirror`。任何缺失均回滚并返回 `422 publish_requirements_not_met` 与有序 `missing` 数组。
- **状态与历史**：通过校验后将作品置为 `published`，用 `COALESCE` 写入首次公开时间（`published_at`）并推进 `updated_at`；重复发布仍校验完整性，成功后保留原时间。`TakeDownWork` 同样先锁父作品，仅将状态改为 `taken_down`，保留首次公开时间及全部子项状态；重复下架不写库。两个 HTTP 端点均返回锁内组装的 `AdminWork`，不存在或软删作品返回 404。
- **自动发布事务**：`AutoPublishImportedWork` 与手工发布复用同一个事务内校验辅助函数，不嵌套开启事务。已公开作品返回 `already_published`，已下架作品返回 `skipped_taken_down`，两者均不写库。对于草稿，仅临时提升未软删、当前为 `draft` 且拥有未软删 `active` 分流的发布项，再校验并公开作品；绝不恢复已下架或软删发布项。缺失前提时以内部错误触发整笔事务回滚，临时提升的发布项及时间也恢复原值，然后向调用方返回 `not_ready` 和缺失项、空错误；成功返回 `published`。
- **导入顺序与报告**：`--auto-publish` 默认关闭，启用后对 `created`、`updated`、`unchanged` 行在媒体同步完成后执行，跳过墓碑作品和入库失败行。报告保留入库结果，逐行记录 `auto_publish` 与可选 `auto_publish_missing`，汇总 `published` 只统计本轮新公开的作品。缺少发布条件不计失败；自动发布执行错误记录为 `auto_publish: "failed"` 和行错误、计入 `failed`，保留已提交的入库及媒体结果并继续后续行。取消或超时中止整个运行，被中断行不计失败。
- **并发验证**：临时 schema 集成测试让两个事务在同一池的独立连接上同时竞争父作品锁，覆盖两条分流同时停用，以及删除一条分流并停用另一条；两组均要求恰好一条写入成功、另一条返回 `ErrLastActiveMirror`，最终作品仍公开且恰好保留一条有效 `active` 分流。

### 媒体事务与对象补偿

- **存储适配与启动强校验**：`objstore` 仅封装 S3 兼容的 `Put` / `Delete`，使用已批准 AWS SDK v2 的核心、静态凭据和 S3 子模块；显式注入端点与凭据，不加载 AWS profile 或其他凭据链。上传使用可重读字节流和已知 `ContentLength`，只在协议要求时启用请求校验和。`cmd/server serve` 与离线 `cmd/importer --sync-media=true` 在启动时强制要求完整合法的 `S3_*` 配置（缺失即拒绝启动）；仅 `server migrate`、`server create-admin` 与纯数据库导入（`--sync-media=false`）不读取对象存储配置。
- **格式与资源边界**：忽略外站 Content-Type 和文件名后缀，按内容接受 JPEG、PNG、GIF、WebP。单图最多 15 MiB，宽高均为 1～10000 且总像素不超过 4000 万；JPEG/PNG/GIF 先解码尺寸再执行标准库解码，WebP 仅使用标准库验证 RIFF 容器和 VP8/VP8L/VP8X 块头、解析尺寸，不实现完整像素解码。计算字节 SHA-256，并生成 `works/<work_id>/<random_uuid>.<ext>` 唯一对象键；作品目录为十进制正整数，文件名 UUID v4 在上传前独立随机生成，与媒体主键无关。
- **抓图网络边界**：仅接受无凭据与片段的 HTTP/HTTPS URL，单图下载总超时 20 秒，最多跟随 5 次重定向并逐次校验 URL。下载传输禁用环境代理，每次 DNS 解析后检查全部地址，拒绝回环、私网、链路本地、CGNAT、多播、未指定地址及对应 IPv4-mapped IPv6，再直接拨号已验证 IP；不会在校验之后按域名重新拨号。
- **事务宿主与封面**：所有媒体登记、更新、软删均在 `works` 的事务中先锁未软删父作品行，再校验或修改媒体。导入在抓图前按包含墓碑的 `(work_id, source_url)` 预检，并在登记事务内复核去重；仅当封面字段未锁定且当前没有有效未软删封面时自动绑定导入封面。人工上传或更新只有 `cover` 角色可设置封面，并将 `cover_media_id` 并入字段锁（`locked_fields`）。
- **删除与更新时间**：删除已公开作品当前封面返回携带 `missing: ["cover"]` 的 `works.PublishRequirementsError`，统一映射为 `422 publish_requirements_not_met`；未公开作品先清空当前封面引用，再软删媒体。软删保留来源墓碑和对象文件。`cover`、`banner`、`screenshot` 的实际新增、字段修改、排序或软删，以及封面引用实际改变，均在同一事务刷新父作品 `updated_at`；普通 `body` 变更、无变化更新和仅增加现有封面的字段锁不推进作品时间。
- **补偿与提交未决**：对象先上传，随后独立执行作品媒体事务。业务拒绝、作品不存在、去重跳过或已确认回滚时，用独立 5 秒上下文尽力删除本次唯一新对象；并发去重绝不删除已有记录的对象。连接中断等提交结果未决时，用独立 5 秒上下文按 `storage_key` 查库，仅查明无记录才删除；已存在或查询失败均保留对象，并记录对象键告警供人工核查，清理失败同样告警，不引入媒体 GC 或新状态机。
- **后台媒体契约**：三个端点均要求允许的 Origin 和管理员会话。`POST /api/admin/works/{id}/media` 接收单个 `file` 及 `role`、可选 `safety_level`（默认 `unrated`）、`set_as_cover`，整体 multipart 请求上限为 15 MiB 加 64 KiB；成功返回 201。`PATCH /api/admin/media/{id}` 修改分级、排序或设置封面，返回 200；`DELETE /api/admin/media/{id}` 软删成功返回 204。响应 `AdminMedia` 显式输出管理所需元数据与格式化 URL，不输出存储键、哈希或原始来源地址。
- **离线同步规则**：启用 `--sync-media` 后，作品结果为 `created`、`updated`、`unchanged` 都执行候选同步，仅跳过作品墓碑和失败行；同 URL 角色按 `cover > banner > screenshot` 去重，只有没有主封面候选时才采用 `cover_sfw`。单候选的 `sexual` / `violence` 维度均缺失（空值或 `null`）时为 `unrated`，仅一个维度缺失时采用另一维度的解析结果，因此缺失维度保留另一维度已知的 `safe` 评级；两个维度均非缺失时，按 `explicit > suggestive > unrated > safe` 取更严格等级。同 URL 多候选继续按此等级顺序保守合并。字符串按已知等级解析，数值保守归档为 `0 → safe`、`0 < n <= 1 → suggestive`、`n > 1 → explicit`，负数、非空未知值或显式 `unrated` 为 `unrated`。去重后应用默认 8 张的截图配额；超额截图按有效正数宽高的像素面积稳定降序入选，缺失或非正数尺寸的面积记为 0，同面积保持输入顺序。单图失败写入 `Detail.MediaWarnings` 并累计 `Report.MediaWarnings`，不将已入库作品计为失败；遇取消或超时则终止整个运行，已完成的作品事务保持提交结果。

### 管理员鉴权、会话与同源写保护

`cmd/server` 构造一个共享的 `auth.Service`，经 `httpapi.SessionService` 注入 HTTP 接入层；`auth` 不引用 Gin 或 HTTP，Cookie 读写仅在 `httpapi`。账号和会话沿用现有数据库表，Argon2id 使用既有的 `golang.org/x/crypto/argon2`，不引入额外运行服务。

- **密码与资源边界**：Argon2id 参数为 `m=65536 KiB, t=3, p=1`，使用 16 字节安全随机盐与 32 字节派生键，存储自描述 PHC 字符串并以常量时间比较派生键。每个共享服务最多同时执行 4 次计算，排队响应上下文取消；已开始的计算完成后才释放名额。未知用户名使用预生成虚拟哈希执行相同计算，避免跳过哈希造成明显的用户名枚举时差；当前校验器仅接受服务生成的固定版本和参数，避免异常存量参数申请无界资源。
- **初始化与密码重置**：`server create-admin --username NAME` 从 `ADMIN_PASSWORD` 或互斥的 `--password-stdin` 单行输入获取密码，拒绝密码参数及额外位置参数，日志不输出密码或令牌。用户名去除首尾空白后为 1～64 字符且不含空白或控制字符，密码为 12～128 字节；在同一事务中创建/更新管理员、启用账号并撤销该用户全部会话。登录在事务外校验密码，再锁用户行复核哈希、角色与启用状态后创建会话，与重置操作串行化，阻止并发旧密码登录留下新会话。
- **会话持久化与实时校验**：原始令牌含 32 字节安全随机数，使用无填充 base64url 编码，数据库仅存 32 字节 SHA-256 摘要，默认 7 天到期。每次鉴权联查 `sessions` 与 `users`，要求未过期、账号启用且角色为 `admin`；`last_seen_at` 超过 1 分钟时才条件更新，登录顺带清理该用户已过期会话，登出按摘要删除会话。
- **Cookie 与路由**：`POST /api/admin/session` 创建会话，`DELETE /api/admin/session` 撤销会话。登录严格解码上限 4096 字节的请求体，成功返回管理员基本身份和 `expires_at`，原始令牌仅写入 `moon_admin_session` Cookie；Cookie 为 `HttpOnly`、`SameSite=Lax`、`Path=/`，`Secure` 默认开启，`Max-Age` 对齐会话到期时间。登出需有效管理员会话，撤销后清 Cookie 并返回 204；无效、过期、已撤销或禁用账号返回 `auth.ErrUnauthenticated`，统一映射为 `401 unauthenticated` 并清 Cookie；已认证的非管理员返回 `auth.ErrForbidden`，映射为 `403 forbidden`。
- **同源与代理边界**：`RequireAdminOrigin` 对 `/api/admin/*` 的 `POST/PATCH/PUT/DELETE`（含登录、登出及未知路径）要求唯一的 `Origin` 请求头精确匹配 `ADMIN_ALLOWED_ORIGINS`，缺失或不匹配返回 403，不根据 `Host` 或转发头推断允许源。后续受保护路由复用 `RequireAdmin`，将实时身份写入标准请求上下文。
- **登录限速**：仅限制登录 POST，按 Gin `ClientIP()` 对每个 IP 采用每分钟 10 次的滑动窗口，触发时返回 `429 rate_limited` 和秒数形式的 `Retry-After`。进程内最多保留 4096 个 IP，容量满时优先淘汰过期项，再淘汰最旧项；没有后台清理 goroutine。Gin 默认不信任任何代理头，只有显式配置的 `TRUSTED_PROXIES` IP/CIDR 能提供转发客户端 IP；多实例部署会各自计数，进程重启会重置窗口。

### 公开作品查询与可见性

`cmd/server` 显式构造 `works.Service` 并注入 `httpapi.WorkCatalog`，HTTP 接入层负责参数校验、DTO 白名单映射与媒体 URL 格式化，不直接引用 `store`；业务层返回领域模型与媒体存储键（`storage_key`），不依赖 HTTP 或 OpenAPI DTO。

- **列表**（`GET /api/v1/works`）：按 `updated_at DESC, id DESC` 返回 `items`、`total`、`page` 与 `page_size`，页码默认 1，单页默认 20、最大 50；支持频道（`channel`）、内容分级（`content_rating`）和最多 100 字符的关键词（`q`）筛选。SQL 使用 `sqlc.narg()` 表示可选条件，对标题与别名进行不区分大小写的子串匹配，并转义 `%`、`_`、`\` 以按字面量搜索。计数与当前页共享只读快照，越界页保留总数并返回空数组。
- **详情**（`GET /api/v1/works/{slug}`）：`ListPublicWorks` 与 `GetPublicWorkBySlug` 均在只读 `REPEATABLE READ` 事务内读取，避免多次查询跨越并发修改或下架而产生撕裂结果；未公开、软删或不存在的作品统一返回 `works.ErrNotFound`，不暴露隐藏状态。
- **四层过滤**：作品必须已公开且未软删；媒体必须归属当前作品且未软删；发布项必须归属当前作品、已公开且未软删；分流必须隶属上述可见发布项、状态为 `active` 且未软删。列表通过带归属及软删条件的封面关联排除失效封面；详情按封面引用匹配有效封面，选择排序最前的横幅并输出截图，媒体、发布项和分流各按 `sort_order ASC, created_at ASC, id ASC` 稳定排序。
- **下载分组**：没有可见 `active` 分流的发布项不输出，详情仅按 `base`、`patch_tool`、`extra` 顺序输出非空分组；数组字段为空时均输出 `[]`。公开 DTO 不含导入幂等键、字段锁、来源追踪、软删标记、媒体存储键与原始来源地址或 `origin`，通过明确字段映射隔离持久化结构。
- **媒体地址**：可选配置 `PUBLIC_MEDIA_BASE_URL` 接受无凭据、查询串及片段的 HTTP/HTTPS URL 或以单个 `/` 开头的站内路径前缀，去除首尾空白及末尾 `/`；未配置时使用 `/media`。HTTP 层逐段转义存储键后拼接 URL，业务层不拼接域名；该前缀仅定义公开地址，媒体托管服务由部署环境提供。

## 3. 数据库表关系与约束设计意图

完整字段类型与索引定义以 `db/migrations/00001_init.sql` 为唯一事实来源。全部 7 张核心表均已接入相应读写路径：作品、资源、分流和外部引用用于离线入库，媒体用于上传、转存与公开查询，账号与会话用于管理员鉴权。

作品（`works`）、资源发布项（`resource_releases`）、下载分流（`download_mirrors`）、媒体资产（`media_assets`）与外部来源引用（`external_source_refs`）采用数据库生成的 `BIGINT` 自增主键，内容关联使用同类型 ID。外部引用的 `entity_id` 按 `entity_type` 指向作品或发布项，由业务层维护归属；封面（`cover_media_id`）为可空 `BIGINT`，通过复合外键约束同作品归属。Go 中非空 ID 使用 `int64`，可空 ID 使用 `pgtype.Int8`，先检查 `Valid` 再读取数值，空值不以 `0` 代替。稳定导入键（`work_key`）、账号与会话主键保留 UUID，离线暂存库与 JSONL v1.0 契约保持独立。

作品 URL 标识（`slug`）与内容主键分离：默认值固定为 8 位小写 Base36（`^[0-9a-z]{8}$`），不足 8 位左补零，空间为 `36^8 = 2,821,109,907,456`。导入首次创建按域前缀 `moonpsalms:work-slug:v1\0`、`work_key` 的 16 字节、依次大端编码的候选序号与拒绝采样序号计算 SHA-256，取前 8 字节为大端 `uint64`，仅采纳小于 `(MaxUint64 / 36^8) * 36^8` 的值再取模；拒绝尾区递增采样序号，生成稳定且无模偏的候选。每次导入先锁定 `work_key`，已有作品与软删墓碑始终沿用库内 slug，标题变化和重跑导入均不重新生成。后台省略或传入空白 slug 时，以安全随机源读取 8 字节并按相同拒绝采样规则生成短码；管理员显式创建或编辑的非空 slug 保留输入，不受 8 位格式约束。

仅作品首次插入触发 `23505` 且约束名为 `works_slug_key` 时，自动 slug 路径才回滚整个事务并重新尝试，最多 8 次；导入依次使用候选序号 `0..7`，每次重开事务仍先锁 `work_key`，使同一导入身份的并发创建收敛为一部作品。显式 slug 冲突立即返回 409，其他唯一冲突、取消与连接错误按原错误路径返回。序列允许因回滚产生间隙，不承诺主键连续。取舍见 [ADR-011](./adr/011-use-bigint-ids-and-base36-work-slugs.md)。

```mermaid
erDiagram
    works ||--o{ resource_releases : "work_id (CASCADE)"
    resource_releases ||--o{ download_mirrors : "release_id (CASCADE)"
    works ||--o{ media_assets : "work_id (CASCADE)"
    media_assets |o--o| works : "(work_id, id) -> (id, cover_media_id) RESTRICT"
    works ||--o{ external_source_refs : "entity_type='work' (业务层维护)"
    users ||--o{ sessions : "user_id (CASCADE)"
```

仅看单表列名不易直接看出的 5 项核心数据库约束意图：

| 约束位置 | 设计意图 |
| :--- | :--- |
| **三层导入幂等键均包含软删行** | `works (work_key)`、`resource_releases (release_key) WHERE release_key IS NOT NULL`、`download_mirrors (provider, source_key) WHERE source_key IS NOT NULL` 均**不附加** `deleted_at IS NULL`。重跑导入命中软删墓碑时直接识别并跳过，防止重新插入复活已删数据。 |
| **`download_mirrors` 单链与文件清单互斥** | `CHECK` 约束强制手工外链（`url IS NOT NULL` 且 `files = '[]'`）与导入文件组（`url IS NULL` 且 `jsonb_array_length(files) > 0`）严格二选一，避免同一分流出现两套冲突下载地址；人工换链与导入刷新共用 `'endpoints'` 字段锁。 |
| **封面复合外键与归属闭环** | `media_assets` 声明 `UNIQUE (work_id, id)`，`works` 声明 `FOREIGN KEY (id, cover_media_id) REFERENCES media_assets (work_id, id) ON DELETE RESTRICT`。在数据库层保证作品封面只能绑定归属自身的媒体，且禁止硬删仍被引用为封面的媒体行；草稿硬删时先置空 `cover_media_id` 再删除 `works` 即可级联清理所属媒体行。 |
| **媒体来源墓碑去重** | `media_assets_work_source_url_uq` 在 `(work_id, source_url) WHERE source_url IS NOT NULL` 上唯一且覆盖软删行：后台软删某张导入图片后保留墓碑，阻止后续重跑导入把同一外站图片重新抓回。 |
| **外部引用行级唯一 vs 作品全局唯一** | `external_source_refs` 允许单部作品挂载同一数据源的多条 `release` 级引用（如多个 VNDB `rID`）；同时通过部分唯一索引 `(source, external_id) WHERE entity_type = 'work' AND external_entity_kind = 'work'` 阻止两部不同作品绑定同一外部作品身份。 |

## 4. JSONL v1.0 幂等入库与字段锁（`locked_fields`）数据流

`cmd/importer` 消费暂存库导出的不可变 JSONL（`schema_version = "1.0"`），经 `internal/importer` 逐行流式校验后交由 `internal/works` 按事务写入主库：

JSONL v1.0 记录不含行级频道（`channel`）字段，新建作品的频道由 `cmd/importer --default-channel` 按批次指定，既有作品保持库内频道。RPG 行级频道自动识别留待后续契约扩展支持。

1. **线格式校验与跨语言哈希复算**（`internal/importer`）：
   - 顶层记录拒绝未知字段（单行上限 16 MiB），强制校验必填数组、连续正整数分卷号 `part_no`，以及不含敏感查询参数的 `http`/`https` 链接。
   - 剔除 `content_hash` 后，严格按 ECMAScript `JSON.stringify` 数字格式、`-0` 归零、UTF-16 键序及原始 `<>&` / `U+2028` / `U+2029` 规则重算 canonical SHA-256，与版本化金样 `internal/importer/testdata/golden_v1.jsonl` 对齐。
   - 从作品入库聚合剥离审核依据（`review_basis`）、媒体候选（`media_candidates`）与 OpenList 本地目录字段，仅向 `internal/works` 传递领域聚合数据；媒体候选另行去重、求值与裁剪后交由 `internal/media` 转存。
   - 会社角色仅接受 `developer`、`publisher` 及历史 v1.0 的 `circle`、`brand`；完成原始记录哈希校验后，将后两种角色归为 `developer`，按名称与归一化角色保序去重，业务入库边界再次防御归一化。主库写入及公开、后台 API 契约采用 `developer` / `publisher` 二元角色，后台人工创建或编辑拒绝空白会社名称与其他角色；历史金样保持原始哈希。
2. **逐行独立事务与取消语义**（`internal/importer`）：
   - 单行解析失败或业务唯一冲突仅回滚该行事务，记入输出 JSON 报告的失败明细并继续处理后续行，CLI 最终以非零状态码退出。
   - 收到 `context.Context` 取消或超时信号（如 `SIGINT` / `SIGTERM`）时立即中止后续处理并向上返回取消错误，被中断的行不计入业务失败计数。
3. **行锁顺序、字段锁求值与变更统计**（`internal/works`）：
   - **作品行锁与软删墓碑（`deleted_at`）拦截**：单行事务内先按 `work_key` 对目标 `works` 行加 `FOR UPDATE` 锁（不存在则并发安全插入）。若目标作品存在软删墓碑（`deleted_at IS NOT NULL`），整行标记 `skipped_tombstone` 并立即返回，不恢复已删作品。
   - **跨作品外部身份冲突检查**：校验输入 `external_refs` 中作品级引用（`entity_kind = "work"`）未被其他作品占用，并以数据库部分唯一索引兜底并发冲突。
   - **作品字段锁与更新时间分离判定**：对照作品 `locked_fields` 计算生效列值（其中 `official_links` 未锁定时保留全部人工条目 `origin = "manual"`，再按 URL 比较键追加尚未出现的导入条目并保留非空白标签；已锁定时原样保留整列）。URL 比较键由转为小写并剥离前导 `www.` 的主机、剥离不区分大小写的 `/index.html`、`/index.htm` 与非根路径尾斜杠的路径，以及规范化查询串组成；协议不参与比较键，HTTP 与 HTTPS 的同页链接合并，不同查询参数的作品页保持独立。后台人工 PATCH 保留显式数组的原有三态比较语义。数据库层按语义差异（含 PostgreSQL 原生 JSONB 相等语义）判定实际变化：仅当业务列或字段来源（`field_provenance`）发生实际变化时才刷新 `updated_at` 并记为 `updated`；若变化全部被 `locked_fields` 拦截、仅输入 `content_hash` 改变，则单独推进 `last_import_hash` 而不刷新 `updated_at`，导入结果保持 `unchanged`。
   - **发布项依赖拓扑求值**：对每条发布项按 `release_key` 加 `FOR UPDATE` 锁，校验归属当前作品且未软删后，严格按依赖顺序合并 `resource_releases.locked_fields` 与派生规则：
     1. 确定生效 `languages`（已锁定则取库内值）；
     2. 基于生效语言将输入 `localization_type = "multi"` 归并为 `official_zh` 或 `raw`，并将输入渠道/平台中的 `steam` / `dl` / `dvd_bd` 归一化为 `platform = "pc"`（分别以 `Steam 版`、`DL 版`、`DVD/BD 版` 并入候选版本标签（`edition_tags`），同义旧标签规范化去重）、`emulator` 归一化为 `other`；版本标签过滤 `18禁ゲーム`、`一般ゲーム`、`同人ゲーム`，汉化组中的引擎重制说明移入版本标签并统一为 `Ren'Py rewrite`，这些标签清理不改变作品内容分级；
     3. 应用 `resource_role`、`localization_type`、`platform`、`edition_tags`、`game_version`、`localization_groups` 源列锁；
     4. 基于**已应用锁的生效源列**、作品生效 `content_rating` 及输入修正标签，推导 `display_group`、`censorship` 与展示 `title`；标题依次连接资源角色、平台展示词、汉化类型及可选汉化组、排除纯渠道标签的特色版本标签和可选游戏版本，以 ` · ` 分隔，例如“本体 · PC · 民间汉化（绿茶汉化组） · 重制版 · ver2.1”，最后再对这三个派生列自身应用字段锁。
   - **下载分流同步**：按 `(provider, source_key)` 加锁定位分流，校验归属与软删墓碑；仅当 `'endpoints'` 未被锁定时更新文件清单（`files`）并保持 `url = NULL`，不改动可用状态（`availability_state`）、排序、提取码/解压密码与备注。
