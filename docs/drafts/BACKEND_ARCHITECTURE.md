# 后端代码架构（MVP 定稿）

> 本文为 MVP 阶段的后端 Go 分层与数据落地设计，对应架构决策 [ADR-010](../adr/010-backend-layered-architecture-and-import-contract.md)。与 [MVP 施工规范](../product/MVP_SCOPE.md) 冲突时，以 MVP 施工规范为准。

依据：[MVP 施工规范](../product/MVP_SCOPE.md)、[离线导入暂存库设计](./STAGING_DATABASE.md)、[领域模型设计](../design/DOMAIN_MODEL.md)中的命名约束，以及暂存导出脚本实际产出的版本化 JSONL（`schema_version = "1.0"`）。

形态：模块化单体。在线服务与离线入库共用同一 Go module，编译为两个独立入口，离线导入不打入在线服务镜像。

**已落地**：`server serve` / `server migrate`、`GET /healthz`、JSONL v1.0 数据库导入、`works.Service.UpsertFromImport`、字段锁与墓碑保护、统一 goose 迁移及隔离 schema 集成测试。领域值类型在 `works` 中共享，JSONL 顶层与离线路径格式由 `importer` 独立定义。

**后续规划切片**：业务查询与后台编辑、发布守卫、`media`、`auth`、`metadata`、`objstore`、`server create-admin`、媒体转存与自动发布。当前 `--sync-media` 默认关闭，传 `true` 返回未实现错误；`--auto-publish` 尚未提供。下文标为规划的接口、流程和目录不代表可用能力。

## 1. 系统总览

下图展示目标蓝图；前端、鉴权、对象存储和外部元数据接入属于后续切片。

```mermaid
flowchart LR
    Browser["浏览器"] --> Proxy["HTTPS 反向代理"]
    Proxy -->|"/ 与 /admin"| Next["Next.js"]
    Proxy -->|"/api"| Server["cmd/server (Go + Gin)"]
    Next -->|"SSR 取数"| Server
    Server --> PG[("PostgreSQL 主库")]
    Server --> B2[("B2 / S3")]
    Server -->|"后台按 ID 辅助填充"| ExtAPI["VNDB / Bangumi / NextMoe"]

    subgraph Offline["离线导入（本地运行，不部署）"]
        Stage["Node.js scripts/staging\n采集 / 聚合 / 审核 / 导出"] --> Staging[("moonpsalms_staging")]
        Stage --> JSONL["版本化不可变 JSONL"]
        JSONL --> Importer["cmd/importer (Go)"]
    end
    Importer --> PG
    Importer -->|"--sync-media 转存候选图"| B2
```

- `/api` 由反向代理转发给 Go 服务，前台、后台与 API 同源，后台会话使用 `HttpOnly` Cookie，不处理 CORS。
- 离线采集、缓存、重排与审核留在 Node.js `scripts/staging/` 与本地 `moonpsalms_staging` 库；Go `cmd/importer` 只消费导出后的不可变 JSONL 并通过业务层写入主库。

## 2. 目录布局

```text
moonpsalms-go/
├── cmd/
│   ├── server/
│   │   └── main.go             # serve / migrate；create-admin 为后续规划
│   └── importer/
│       └── main.go             # JSONL → works 数据库导入；媒体同步与自动发布为后续规划
├── internal/
│   ├── works/                  # 核心业务：Work、ResourceRelease、DownloadMirror
│   │   ├── service.go          # Service struct 与构造函数
│   │   ├── work.go             # 后续规划：Work CRUD、列表检索、slug 详情
│   │   ├── release.go          # 后续规划：ResourceRelease CRUD、排序、发布状态
│   │   ├── mirror.go           # 后续规划：DownloadMirror CRUD、排序、可用状态
│   │   ├── publish.go          # 后续规划：发布校验、PublishWork / TakeDownWork
│   │   ├── guard.go            # 后续规划：已公开作品最后可用分流与必填项保护
│   │   ├── lock.go             # 导入字段锁标识与检查
│   │   ├── import.go           # UpsertFromImport 事务编排（含 external_source_refs）
│   │   ├── import_types.go     # 共享领域值类型与导入输入
│   │   ├── import_rules.go     # 按生效源列推导发布项字段
│   │   └── errors.go           # 导入业务错误
│   ├── media/                  # 后续规划：媒体记录、后台上传与候选图转存
│   ├── auth/                   # 后续规划：管理员账号与 PostgreSQL 会话
│   ├── metadata/               # 后续规划：按外部 ID 拉取单条详情
│   ├── importer/               # JSONL 解析校验、调用 works 入库与报告输出
│   ├── httpapi/                # 健康检查、请求日志与恢复中间件
│   ├── store/                  # sqlc 生成代码 + pool.go / tx.go / migrate.go
│   ├── config/                 # LoadBase / LoadServer 与标准 slog 初始化
│   └── objstore/               # 后续规划：S3 兼容客户端
├── db/
│   ├── migrations/             # goose 版本化 SQL 迁移（嵌入 server 二进制，sqlc 从此读 schema）
│   └── queries/                # sqlc 查询文件，按表拆分
│       ├── works.sql
│       ├── releases.sql
│       ├── mirrors.sql
│       ├── media.sql           # 后续规划
│       ├── external_refs.sql
│       └── auth.sql            # 后续规划
├── scripts/                    # Node.js 离线采集、预处理、暂存库审核与 JSONL 导出
├── web/                        # Next.js
├── deploy/                     # docker-compose.yml、反向代理配置、定时 pg_dump 备份脚本
├── sqlc.yaml
└── go.mod
```

## 3. 包职责与依赖边界

下表给出目标职责；`works` 当前实现导入，`httpapi` 当前实现健康检查，`media`、`auth`、`metadata`、`objstore` 尚未落地。

| 包 | 职责 | 禁止事项 |
| :--- | :--- | :--- |
| `works` | 作品、资源发布项、分流与外部引用的增删改查；发布校验；最后可用分流拦截；`locked_fields` 保护；导入幂等入库 | 不引用 `gin`、`net/http`、CLI 参数解析 |
| `media` | `media_assets` 记录维护；后台图片上传到对象存储；供 `importer` 按 `source_url` 幂等转存外部候选图 | 不处理资源下载分流文件 |
| `auth` | 用户账号与角色校验（MVP 仅 `admin` 可访问后台）、Argon2id 密码哈希、会话创建/校验/销毁 | 不处理 HTTP Cookie 细节（留在 `httpapi`） |
| `metadata` | 供后台输入 VNDB / Bangumi / NextMoe ID 拉取单条详情以辅助填充空白字段 | 不写数据库；不在 Go 内重复实现离线批量采集、多源搜索重排或本地 API 缓存 |
| `importer` | 解析并校验 JSONL（`schema_version`、`content_hash`）；依次调用 `works` 与 `media` 完成事务入库、可选媒体转存与可选发布校验 | 不被 `cmd/server` 引用；不绕过业务层直接写 `store` |
| `httpapi` | 路由、鉴权/日志/恢复中间件、DTO 校验、Cookie 管理、业务错误到 HTTP 状态码的集中映射 | 不写业务规则；不直接调用 `store` 执行写操作 |
| `store` | sqlc 查询；`NewPool`；`WithTx`；基于现有连接池的 `Migrate` | 不含业务判断 |
| `config` / `objstore`（规划） | 环境配置与 slog 初始化／对象存储客户端 | 不含业务逻辑 |

```mermaid
flowchart TD
    CmdServer["cmd/server"] --> HTTPAPI["httpapi"]
    CmdServer --> Infra["config / objstore（规划）"]
    CmdImporter["cmd/importer"] --> Importer["importer"]
    CmdImporter --> Infra
    HTTPAPI --> Works["works"]
    HTTPAPI --> Auth["auth"]
    HTTPAPI --> Media["media"]
    HTTPAPI --> Metadata["metadata"]
    Importer --> Works
    Importer --> Media
    Works --> Store["store"]
    Auth --> Store
    Media --> Store
    Media --> ObjStore["objstore"]
```

**强制依赖规则**：
1. 依赖单向流动：传输/入口层（`httpapi`、`importer`）→ 业务层（`works`、`auth`、`media`、`metadata`）→ `store` / `objstore`。禁止反向依赖与循环依赖。
2. 业务层函数签名只接收 `context.Context` 和普通参数，返回业务值与业务错误；`httpapi` 传入 `c.Request.Context()`，`*gin.Context` 不得越过 `httpapi`。
3. 所有主库写操作经过业务层；`httpapi` 与 `importer` 不直接调用 `store` 做写操作。
4. 依赖组装只在 `cmd/*/main.go` 完成：显式构造配置、连接池、对象存储客户端与各 service，不使用全局变量、`init()` 副作用或 DI 框架。
5. 不为单一实现预先抽象接口；`store.Queries` 与 `*pgxpool.Pool` 直接注入业务层。

## 4. 主库核心表结构（7 张表）

以下 DDL 与 `db/migrations/00001_init.sql` 一致；媒体、账号和会话表已建，相关业务服务仍属规划。除多态表 `external_source_refs` 的目标存在性与硬删清理由业务层事务保证外，其余外键、唯一约束与状态合法值下沉至 PostgreSQL。

```sql
-- 1. 作品主表
CREATE TABLE works (
    id                UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    work_key          UUID UNIQUE,                          -- 暂存库 work_registry.work_key；纯后台手工作品可为 NULL
    slug              TEXT NOT NULL UNIQUE,                 -- 可变更 URL 标识；关联一律使用 id
    channel           TEXT NOT NULL DEFAULT 'galgame'
                      CHECK (channel IN ('galgame', 'rpg')),
    title             TEXT NOT NULL,
    titles            JSONB NOT NULL DEFAULT '[]'::jsonb
                      CHECK (jsonb_typeof(titles) = 'array'),       -- [{lang, value, is_machine, source}]
    aliases           TEXT[] NOT NULL DEFAULT '{}',                 -- 标题与别名搜索用
    intros            JSONB NOT NULL DEFAULT '[]'::jsonb
                      CHECK (jsonb_typeof(intros) = 'array'),       -- [{lang, value, is_machine, source}]
    release_date      TEXT,                                         -- YYYY-MM-DD 或外部不完整日期文本
    companies         JSONB NOT NULL DEFAULT '[]'::jsonb
                      CHECK (jsonb_typeof(companies) = 'array'),    -- [{name, role}]
    official_links    JSONB NOT NULL DEFAULT '[]'::jsonb
                      CHECK (jsonb_typeof(official_links) = 'array'), -- [{url, source, label?, origin}]
    cover_media_id    UUID,                                         -- 复合外键在 media_assets 建表后追加
    content_rating    TEXT NOT NULL DEFAULT 'sfw'
                      CHECK (content_rating IN ('sfw', 'nsfw')),
    publication_state TEXT NOT NULL DEFAULT 'draft'
                      CHECK (publication_state IN ('draft', 'published', 'taken_down')),
    locked_fields     TEXT[] NOT NULL DEFAULT '{}',                 -- 后台人工修改过的字段名集合
    field_provenance  JSONB NOT NULL DEFAULT '{}'::jsonb
                      CHECK (jsonb_typeof(field_provenance) = 'object'),
    last_import_hash  TEXT,                                         -- 最近处理的 JSONL content_hash
    published_at      TIMESTAMPTZ,                                  -- 首次公开时间（COALESCE(published_at, NOW())，下架/转草稿永不清空，用于判断是否曾公开）
    created_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at        TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at        TIMESTAMPTZ
);

CREATE INDEX works_public_list_idx
    ON works (publication_state, channel, updated_at DESC)
    WHERE deleted_at IS NULL;

-- 2. 资源发布项表
CREATE TABLE resource_releases (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    work_id              UUID NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    release_key          TEXT,                              -- 暂存库稳定发布项键；手工创建可为 NULL
    display_group        TEXT NOT NULL DEFAULT 'base'
                         CHECK (display_group IN ('base', 'patch_tool', 'extra')),
    resource_role        TEXT NOT NULL
                         CHECK (resource_role IN (
                             'main', 'dlc', 'patch', 'ost', 'artbook_extra',
                             'save', 'doc', 'mod', 'tool', 'other'
                         )),
    title                TEXT NOT NULL,
    localization_type    TEXT NOT NULL DEFAULT 'unknown'
                         CHECK (localization_type IN (
                             'raw', 'fan_zh', 'official_zh', 'ai_or_mtl',
                             'none', 'unknown'
                         )),
    languages            TEXT[] NOT NULL DEFAULT '{}',
    platform             TEXT NOT NULL DEFAULT 'pc'
                         CHECK (platform IN (
                             'pc', 'krkr', 'tyranor', 'ons', 'android',
                             'psp', 'switch', 'macos', 'linux', 'other', 'none'
                         )),
    game_version         TEXT,
    localization_groups  TEXT[] NOT NULL DEFAULT '{}',
    edition_tags         TEXT[] NOT NULL DEFAULT '{}',
    censorship           TEXT NOT NULL DEFAULT 'unknown'
                         CHECK (censorship IN ('censored', 'uncensored', 'unknown', 'na')),
    notes                TEXT,                              -- 安装/游玩说明与备注
    sort_order           INT NOT NULL DEFAULT 0,            -- 仅首次导入写入，之后归后台
    publication_state    TEXT NOT NULL DEFAULT 'draft'
                         CHECK (publication_state IN ('draft', 'published', 'taken_down')),
    locked_fields        TEXT[] NOT NULL DEFAULT '{}',
    published_at         TIMESTAMPTZ,                       -- 首次公开时间（COALESCE(published_at, NOW())，永不清空）
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at           TIMESTAMPTZ
);

CREATE UNIQUE INDEX resource_releases_release_key_uq
    ON resource_releases (release_key)
    WHERE release_key IS NOT NULL;

CREATE INDEX resource_releases_work_list_idx
    ON resource_releases (work_id, publication_state, sort_order)
    WHERE deleted_at IS NULL;

-- 3. 下载分流表
CREATE TABLE download_mirrors (
    id                 UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    release_id         UUID NOT NULL REFERENCES resource_releases(id) ON DELETE CASCADE,
    provider           TEXT NOT NULL CHECK (length(trim(provider)) > 0),
    source_key         TEXT,                         -- 导入幂等定位键（不向公开 API 暴露）；手工外链可为 NULL
    url                TEXT,                         -- 单链接下载地址（仅手工外链使用，与 files 严格互斥）
    files              JSONB NOT NULL DEFAULT '[]'::jsonb, -- 文件清单：[{part_no, name, url}]（含单文件与多卷导入，与 url 严格互斥）
    extract_code       TEXT,
    extract_password   TEXT,
    file_size_bytes    BIGINT CHECK (file_size_bytes > 0), -- 精确字节数（1024 进制，前端按 B/KB/MB/GB/TB 录入与展示）
    note               TEXT,
    is_recommended     BOOLEAN NOT NULL DEFAULT FALSE,
    sort_order         INT NOT NULL DEFAULT 0,       -- 仅首次导入写入，之后归后台
    availability_state TEXT NOT NULL DEFAULT 'active'
                       CHECK (availability_state IN ('active', 'broken', 'disabled')),
    locked_fields      TEXT[] NOT NULL DEFAULT '{}', -- 人工修改字段锁（url/files 共用锁键 'endpoints'）
    created_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at         TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at         TIMESTAMPTZ,
    CHECK (
        CASE WHEN jsonb_typeof(files) = 'array' THEN
            (NULLIF(btrim(url), '') IS NOT NULL AND jsonb_array_length(files) = 0)
            OR (url IS NULL AND jsonb_array_length(files) > 0)
        ELSE FALSE END
    )
);

-- 导入分流以 (provider, source_key) 为幂等键，同时兼容手工外链（source_key IS NULL）
CREATE UNIQUE INDEX download_mirrors_provider_source_key_uq
    ON download_mirrors (provider, source_key)
    WHERE source_key IS NOT NULL;

CREATE INDEX download_mirrors_release_list_idx
    ON download_mirrors (release_id, availability_state, sort_order)
    WHERE deleted_at IS NULL;

-- 4. 媒体资产表（封面、横幅、图库、正文图片统一托管于对象存储）
CREATE TABLE media_assets (
    id              UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    work_id         UUID NOT NULL REFERENCES works(id) ON DELETE CASCADE,
    role            TEXT NOT NULL CHECK (role IN ('cover', 'banner', 'screenshot', 'body')),
    storage_key     TEXT NOT NULL UNIQUE,                   -- works/<work_id>/<media_id>.<ext>
    content_type    TEXT NOT NULL,
    size_bytes      BIGINT NOT NULL CHECK (size_bytes >= 0),
    width           INT,
    height          INT,
    sha256          TEXT,
    safety_level    TEXT NOT NULL DEFAULT 'unrated'
                    CHECK (safety_level IN ('safe', 'suggestive', 'explicit', 'unrated')),
    origin          TEXT NOT NULL DEFAULT 'manual'
                    CHECK (origin IN ('import', 'manual')),
    source_url      TEXT,                                   -- 外部候选图原始安全 URL，用于重跑导入去重
    source_provider TEXT,                                   -- nextmoe / vndb / bangumi
    sort_order      INT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ,
    UNIQUE (work_id, id)
);

-- 包含软删墓碑：普通删图保留来源身份，防止重跑导入重新抓取。
CREATE UNIQUE INDEX media_assets_work_source_url_uq
    ON media_assets (work_id, source_url)
    WHERE source_url IS NOT NULL;

CREATE INDEX media_assets_work_role_idx
    ON media_assets (work_id, role, sort_order)
    WHERE deleted_at IS NULL;

-- 复合外键保证封面图片必须属于同一作品，且拒绝在仍被封面引用时直接硬删媒体行
ALTER TABLE works
    ADD CONSTRAINT works_cover_media_id_fkey
    FOREIGN KEY (id, cover_media_id) REFERENCES media_assets (work_id, id) ON DELETE RESTRICT;

-- 5. 外部来源引用表
CREATE TABLE external_source_refs (
    id                   UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    entity_type          TEXT NOT NULL CHECK (entity_type IN ('work', 'resource_release')),
    entity_id            UUID NOT NULL,
    source               TEXT NOT NULL CHECK (length(trim(source)) > 0),
    external_entity_kind TEXT NOT NULL CHECK (external_entity_kind IN ('work', 'release')),
    external_id          TEXT NOT NULL CHECK (length(trim(external_id)) > 0),
    origin               TEXT NOT NULL DEFAULT 'import' CHECK (origin IN ('import', 'manual')),
    created_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at           TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    -- 单部作品允许挂载同一 source 的多条 release 级引用（如多个 VNDB rID）
    UNIQUE (entity_type, entity_id, source, external_entity_kind, external_id)
);

-- 仅作品级外部身份要求全局反向唯一，防止两部作品绑定同一外部作品条目
CREATE UNIQUE INDEX external_source_refs_work_identity_uq
    ON external_source_refs (source, external_id)
    WHERE entity_type = 'work' AND external_entity_kind = 'work';

CREATE INDEX external_source_refs_entity_idx
    ON external_source_refs (entity_type, entity_id);

-- 6. 用户账号表（单站长管理员账号，不开放公开注册）
CREATE TABLE users (
    id            UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    username      TEXT NOT NULL UNIQUE CHECK (length(btrim(username)) > 0),
    password_hash TEXT NOT NULL,
    role          TEXT NOT NULL DEFAULT 'user' CHECK (role IN ('admin', 'user')),
    is_active     BOOLEAN NOT NULL DEFAULT TRUE,
    created_at    TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at    TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

-- 7. 登录会话表
CREATE TABLE sessions (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id      UUID NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    token_hash   BYTEA NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32), -- 随机令牌的 SHA-256 哈希
    expires_at   TIMESTAMPTZ NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    last_seen_at TIMESTAMPTZ NOT NULL DEFAULT NOW()
);

CREATE INDEX sessions_user_idx ON sessions (user_id);
CREATE INDEX sessions_expires_at_idx ON sessions (expires_at);
```

## 5. JSONL v1.0 到主库的映射与幂等导入契约

### 5.1 字段映射表

| JSONL 字段（`schema_version = "1.0"`） | 目标表与列 | 导入与冲突规则 |
| :--- | :--- | :--- |
| `work_key` | `works.work_key` | 作品主幂等键（按包含软删墓碑的键定位，命中已软删作品则跳过并报告，不隐式复活）；同时校验 `external_refs` 中 `entity_kind = "work"` 的条目未归属其他 `work_id`，冲突时拒绝整行并报错 |
| *(派生)* | `works.slug` | 仅首次插入时生成（规范化标题 + 短哈希或 `work_key` 前缀），重跑导入不改已有 `slug`；`slug` 含软删行保持全局唯一 |
| *(派生)* | `works.channel` | 仅首次插入时写入默认 `'galgame'`（支持 CLI `--default-channel` 覆盖，或由后续导出显式提供），重跑导入不覆盖 |
| `title_primary` | `works.title` | 未在 `works.locked_fields` 中含 `'title'` 时更新 |
| `titles` / `aliases` / `release_date` / `companies` / `intros` / `content_rating` | `works` 同名列 | 按字段名逐列检查 `locked_fields`，未锁定则更新；`content_rating` 一旦人工锁定则不再覆写 |
| `official_links` | `works.official_links` | 导入条目带 `origin: "import"`；合并时保留所有 `origin: "manual"` 条目，若 `'official_links'` 已锁定则整列不更新 |
| `field_provenance` / `content_hash` | `works.field_provenance`、`works.last_import_hash` | 未锁定字段同步导入来源；若仅输入哈希改变，单独推进 `last_import_hash`，保留 `updated_at` 并报告 `unchanged`；后台人工编辑的来源标记属于后续接口契约 |
| `external_refs[]` | `external_source_refs`（`entity_type = 'work'`） | 按 `(entity_type, entity_id, source, external_entity_kind, external_id)` 幂等插入；仅删除本次不再存在的 `origin = 'import'` 行，绝不覆盖或删除 `origin = 'manual'` 行 |
| `releases[].release_key` | `resource_releases.release_key` | 全局部分唯一键 `release_key`；命中既有记录时校验 `work_id` 一致且未软删，跨作品归属相异则拒绝整行并报错，命中软删墓碑则跳过并报告，不自动跨作品搬家 |
| `releases[].resource_role` | `resource_releases.resource_role` + 派生 `display_group` | 默认分组推导：`main`/`dlc` → `base`；`patch`/`save`/`mod`/`tool` → `patch_tool`；`ost`/`artbook_extra`/`doc`/`other` → `extra`。锁定后不覆盖 |
| `releases[].*`（语言、版本、汉化类型/组、平台、标签、修正） | `resource_releases` 对应列 + 派生 `title` | 逐列检查 `resource_releases.locked_fields`；`sort_order` 与 `publication_state` 仅首次插入写入。导入归并规则：① `localization_type = "multi"` 按 `languages` 含 `zh-Hans`/`zh-Hant` 落 `official_zh`、否则落 `raw`；② `platform_or_source` 中的渠道/介质（`steam`/`dl`/`dvd_bd`）落 `platform = 'pc'` 并将原值并入 `edition_tags`，`emulator` 落 `other`；③ `censorship_tags` 归一化为 `censorship`（含无修/无码→`uncensored`、有码→`censored`、SFW 或非游戏本体资源→`na`、其余→`unknown`） |
| `releases[].mirrors[]` | `download_mirrors` | 幂等键 `(provider, source_key)`；丢弃 OpenList 内部的 `namespace`/`dir`/`path`，将全部分卷（含单文件）映射为 `{part_no, name, url}`（取自 `page_url`）写入 `files jsonb` 且 `url = NULL`（与手工单链严格互斥）；命中既有记录时校验 `release_id` 一致且未软删，仅在 `'endpoints'` 未被 `locked_fields` 锁定时刷新 `files`，不改 `availability_state`、`sort_order`、`is_recommended`、`extract_password`、`file_size_bytes` 与备注 |
| `media_candidates[]` | 后续规划：`media_assets` + `works.cover_media_id` | 当前只校验候选字段；后续转存流程见 5.2，不写入裸外链到 `works` |
| `review_basis` | 导入执行报告 | 仅写入 CLI 导入报告用于追溯，不落业务主表 |

> **跨语言解码与哈希校验约定**：`internal/importer` 定义独立的 JSONL v1.0 顶层 DTO，复用 `works.LocalizedText`、`Company`、`ImportLink`、`ImportRef` 等领域值类型，不复用 `store` 行类型；JSONB 编码集中在 `works` 入库处。复算 `content_hash` 必须复现导出管道的 `canonical` 规则（剔除 `content_hash`、键排序、禁用 HTML 转义、处理 `U+2028`/`U+2029` 与无尾换行差异），跨语言金样使用版本化的 `internal/importer/testdata/golden_v1.jsonl`，本地 `data/` 导出仅用于联调。

### 5.2 离线导入的媒体转存（后续规划）

后续实现 `media.Service` 与 `objstore` 后，`cmd/importer` 可通过 `--sync-media` 转存候选图到 S3/B2；当前该标志只接受关闭状态：

1. **同 URL 多用途去重与配额**：候选列表中若同一 `source_url` 同时作为多个 `kind` 出现，按 `cover > banner > screenshot` 优先级决定唯一 `role`（`cover_sfw` 不覆盖主 `cover`）后再计算 `--max-screenshots`（默认 `8`）配额；同一 URL 的安全等级独立合并，取更严格的 `safety_level`（兼容字符串与 VNDB 数值型 `sexual`，空值落 `unrated`）。按包含软删墓碑的 `(work_id, source_url)` 查重，命中已存在或已软删记录直接跳过并报告。
2. **先上传对象再写库**：先下载、校验图片并取得 `content_type`/`size_bytes`/`width`/`height`/`sha256`，上传至唯一 `storage_key`，再在数据库事务内锁住作品、复核作品存在且未软删、检查来源去重并插入 `media_assets`；人工上传采用相同顺序。若写库失败、作品已删除或另一导入已写入同一来源，best-effort 删除本次上传的对象，并记录清理失败的对象键供人工处理。
3. **封面绑定与锁保护**：若 `'cover_media_id'` 未锁定且尚未人工指定封面，在同一作品事务内将已写入、未软删的媒体绑定为封面；若候选命中同作品既有未删媒体，直接复用其 ID。
4. **失败降级**：单张图片拉取或上传失败时记录告警并写入导入报告，**不回滚作品/资源/分流的数据库事务**；若封面未成功转存，作品只能停留在 `draft`，发布校验会明确指出缺少封面。

媒体行必须归属作品，使用 `deleted_at` 表达软删除；对象存储与数据库之间不提供分布式事务，进程在上传与写库之间退出可能留下无引用对象，MVP 通过日志与人工清理处理，不设置独立生命周期状态或脱离作品的清理账本。

### 5.3 导入后发布状态

- **默认行为**：首次导入的作品与资源发布项一律写入 `publication_state = 'draft'`；重跑导入不改动既有作品或资源的 `publication_state`。
- **后续规划的 `--auto-publish`**（当前未提供）：
  - 仅对当前处于 `draft` 的作品生效；**绝不自动重新公开管理员已 `taken_down` 的作品或资源发布项**。
  - 在完成该作品的数据入库与（若开启）媒体转存后，对所属 `draft` 且具备至少 1 条 `active` 分流的资源发布项置为 `published`，再调用 `works.Service.PublishWork(ctx, workID)` 执行标准发布校验。
  - 校验通过则作品转为 `published`；若校验失败（如封面转存失败返回 `ErrPublishRequirementsNotMet`），保留作品为 `draft` 并在导入报告中列出缺失项。

### 5.4 `locked_fields` 人工字段保护与 `PATCH` 语义

- 已实现的导入在事务内先对作品、发布项执行 `FOR UPDATE`，再在 Go 侧将锁定字段保留为数据库原值；`official_links` 已锁定时直接保留整列，不合并候选条目。
- 发布项按依赖顺序求值：先应用 `languages` 锁，再归一化 `multi` 和渠道／平台；随后应用 `resource_role`、`localization_type`、`platform`、`edition_tags`、`game_version` 等源列锁；依据生效源列、已应用作品锁的 `content_rating` 和输入修正标签推导 `display_group`、`title`、`censorship`，最后应用这三个派生列自身的锁。
- 作品和发布项 SQL 接收最终目标值，使用 `IS DISTINCT FROM` 检测实际变化；JSONB 的语义相等由 PostgreSQL 判断。业务列或来源字段变化才推进 `updated_at`；仅 `last_import_hash` 变化不计为 `updated`。分流仍在更新 SQL 中检查 `'endpoints'` 锁。
- 后续后台编辑接口采用三态 `PATCH` DTO（未传／显式 `null`／有值），只把实际改变的字段加入锁集合；分流 `url`/`files` 共用 `'endpoints'` 锁键。后台编辑和解锁需遵循同一作品行锁事务边界，当前不预建锁编辑 API。

## 6. 核心业务契约与并发保护

### 6.1 `works.Service` MVP 方法集

当前仅实现 `UpsertFromImport`；以下查询、编辑、删除和发布方法为后续切片的业务契约。

- **作品**：`ListWorks`、`GetWorkBySlug`、`CreateWork`、`UpdateWork`（三态 `PATCH` + 写 `locked_fields` + 已公开作品必填项保护）、`PublishWork`、`TakeDownWork`、`DeleteWork`（`published_at IS NULL` 草稿允许硬删，曾公开作品仅软删）。
  - 草稿硬删事务顺序：锁 `works` 并确认 `published_at IS NULL` → 读取并暂存关联媒体的对象键 → 置 `works.cover_media_id = NULL` → 清理作品及所属发布项的 `external_source_refs` → 删除 `works`，由外键级联删除媒体、发布项与分流行；事务提交后 best-effort 删除对象，失败记录对象键供人工处理，不保留脱离作品的媒体行或另建清理状态机。
- **资源发布项**：`CreateRelease`、`UpdateRelease`、`ReorderReleases`、`DeleteRelease`（硬删未公开草稿发布项前须锁所属 `works` 行并清理其 `external_source_refs`）。
- **下载分流**：`CreateMirror`、`UpdateMirror`、`ReorderMirrors`、`DeleteMirror`。
- **导入**：`UpsertFromImport(ctx, agg ImportAggregate)`。

### 6.2 发布校验（后续规划：`works/publish.go`）

`PublishWork` 在单个数据库事务内先对目标 `works` 行加行锁（`SELECT ... FROM works WHERE id = $1 AND deleted_at IS NULL FOR UPDATE`），随后校验全部前提：
1. `title` 非空，`channel` 与 `content_rating` 合法。
2. `cover_media_id IS NOT NULL`，且对应 `media_assets` 行存在、未软删、属于该作品。
3. 至少存在 1 条可用的资源发布项：`deleted_at IS NULL`、`publication_state = 'published'`，且其下至少有 1 条 `deleted_at IS NULL` 且 `availability_state = 'active'` 的下载分流。

任一条件不满足时回滚并返回 `ErrPublishRequirementsNotMet`（附结构化缺失项列表）；全部满足则将 `works.publication_state` 置为 `published`、写入 `published_at = COALESCE(published_at, NOW())`；同期发布的 `resource_releases` 同样记录首次公开时间，媒体行不随发布切换状态。

### 6.3 已公开作品完整性与最后可用分流拦截（后续规划：`works/guard.go`）

所有在线写操作、导入与媒体维护遵守统一加锁顺序：**一律先锁 `works` 行（`FOR UPDATE`），再操作或锁定 `resource_releases` / `download_mirrors` / `media_assets` / `external_source_refs`**（跨作品批量操作按 `works.id` 升序加锁），禁止反向加锁导致死锁；`external_source_refs` 写入前须在锁内确认目标存在且未软删。

| 触发操作 | 拦截条件（仅针对 `works.publication_state = 'published'` 且未软删） | 返回错误与状态码 |
| :--- | :--- | :--- |
| `UpdateMirror`（改为 `broken` / `disabled`）、`DeleteMirror` | 执行后该作品下可用资源发布项的 `active` 分流总数变为 0 | `ErrLastActiveMirror` → `409` |
| `UpdateRelease`（改为 `draft` / `taken_down`）、`DeleteRelease` | 执行后该作品下不再存在满足发布前提的可用资源发布项 | `ErrLastActiveMirror` → `409` |
| `UpdateWork`（清空 `title` 或移除/改绑无效 `cover_media_id`） | 破坏已公开作品的必填基础信息或封面约束 | `ErrPublishRequirementsNotMet` → `422` |
| `DeleteMedia`（软删或硬删媒体） | 目标媒体正被已公开作品的 `cover_media_id` 引用 | `ErrPublishRequirementsNotMet` → `422` |

拦截时拒绝变更并要求管理员先补充替代分流/资源，或显式调用 `TakeDownWork` 下架作品，系统绝不静默把公开作品改回草稿或下架。

## 7. 数据访问与 HTTP 接入层

### 7.1 数据访问（`store` + `goose` + `sqlc`）

- **迁移**：`store.Migrate(ctx, pool)` 通过 `stdlib.OpenDBFromPool` 复用连接池配置与 `search_path`，由 goose 执行嵌入的全部 `db/migrations/` SQL；生产 `server migrate` 与集成测试共用该入口，适配器关闭不会关闭调用方的池。
- **sqlc**：配置 `engine: postgresql`、`sql_package: pgx/v5`，`schema` 指向 `db/migrations/`，`queries` 指向 `db/queries/`，生成代码输出至 `internal/store/`，与手写的 `pool.go`、`tx.go`、`migrate.go` 共存。
- **事务**：`store.WithTx(ctx, pool, func(q *store.Queries) error)` 封装 `pgx.BeginFunc` 与 `Queries.WithTx(tx)`。
- **动态筛选与搜索（规划）**：MVP 列表筛选使用 `sqlc.narg()` 处理可选参数（`channel`、`content_rating`、关键词匹配 `title` 与 `aliases`），排序固定为 `updated_at DESC, id DESC`；不引入查询构建库。

### 7.2 HTTP 路由与错误映射（`httpapi`）

当前仅有 `GET /healthz`；下表其他路由、鉴权及业务错误映射均为规划。健康检查失败记录警告并返回 503；恢复中间件原样传播 `http.ErrAbortHandler`，响应开始后只记录 panic 并中止处理，避免追加 500 JSON。服务器的读头、读请求、写响应和空闲超时分别为 5、15、30、60 秒。

| 路径 | 用途 | 鉴权 |
| :--- | :--- | :--- |
| `GET /healthz` | 存活与 PostgreSQL 连通性检查（`pool.Ping`） | 公开 |
| `GET /api/v1/works` | 前台作品列表：分页、主频道筛选、关键词搜索（仅返回 `published` 且未软删作品） | 公开 |
| `GET /api/v1/works/:slug` | 前台作品详情：基础信息、托管媒体（含单图 `safety_level`）、按 `display_group` 分组的可用资源与分流、官方链接、`content_rating`（供前端决定 `noindex` 与遮罩） | 公开 |
| `POST /api/admin/session`、`DELETE /api/admin/session` | 站长登录（签发 `HttpOnly`/`SameSite=Lax` Cookie）、登出 | 公开 / 会话 |
| `GET/POST /api/admin/works`、`GET/PATCH/DELETE /api/admin/works/:id` | 作品列表、创建草稿、语义化局部更新、删除 | 管理员会话 |
| `POST /api/admin/works/:id/publish`、`POST /api/admin/works/:id/takedown` | 发布校验并公开、下架 | 管理员会话 |
| `POST /api/admin/works/:id/metadata-fill` | 按指定 VNDB / Bangumi / NextMoe ID 拉取单条信息，仅返回建议或填充空白字段 | 管理员会话 |
| `POST /api/admin/works/:id/releases`、`PATCH/DELETE /api/admin/releases/:id`、`PUT /api/admin/works/:id/releases/order` | 资源发布项 CRUD、发布状态切换、排序 | 管理员会话 |
| `POST /api/admin/releases/:id/mirrors`、`PATCH/DELETE /api/admin/mirrors/:id`、`PUT /api/admin/releases/:id/mirrors/order` | 分流 CRUD、可用状态切换、排序 | 管理员会话 |
| `POST /api/admin/works/:id/media`、`PATCH/DELETE /api/admin/media/:id` | 封面/图库上传至对象存储、设置封面、调整 `safety_level` 与排序 | 管理员会话 |

> **鉴权实时校验**：`/api/admin/*` 中间件每次校验会话时须联查 `users` 表，同时确认 `sessions.expires_at > NOW()`、`users.is_active = TRUE` 且 `users.role = 'admin'`，确保账号禁用或降级立即生效。

集中错误映射（`httpapi/errors.go`）：

| 业务错误 | HTTP 状态码 | 响应要点 |
| :--- | :--- | :--- |
| `works.ErrNotFound` / `media.ErrNotFound` | `404` | 统一错误码 `not_found` |
| `works.ErrConflict` / `works.ErrLastActiveMirror` | `409` | 明确区分 `last_active_mirror` 与唯一键冲突 |
| `works.ErrPublishRequirementsNotMet` | `422` | 返回 `missing[]` 缺失项清单 |
| `auth.ErrUnauthenticated` | `401` | 清除失效 Cookie |
| `auth.ErrForbidden` | `403` | 已登录但角色非 `admin` |
| 参数校验失败 | `400` | 返回字段错误 |
| 其他未分类错误 | `500` | 记录带请求 ID 的 `slog` 错误日志，不向客户端泄露内部细节 |

## 8. 工程约定与命名约束

- **配置与日志**：全部配置走环境变量，导入和迁移使用 `config.LoadBase()`，在线服务使用 `config.LoadServer()` 额外加载监听地址；`config.NewLogger()` 初始化标准 `slog` JSON 日志，请求日志与 panic 恢复在 `httpapi` 处理。
- **测试分工（按 MVP 底线）**：
  - **Node.js `scripts/` 侧**：文件名分类表驱动单测、暂存合并与导出门禁单测（已有 `scripts/staging/test-*.mjs`）。
  - **Go 后端侧**：单元测试无需数据库；集成测试通过 `DATABASE_URL` 连接 PostgreSQL，在独立临时 schema 中执行完整 goose 迁移并自动清理，覆盖幂等导入、字段锁与派生列、墓碑、错误回滚和媒体外键约束；发布校验与最后可用分流拦截随对应业务接口落地时补充。
- **命名约束**：
  - 核心业务包名固定为 `works`，局部变量可直接使用 `work`。
  - 后台/异步任务与工作流禁止使用 `work*` 词根，统一使用 `job`、`task`、`workflow`。
  - 基础设施包按具体职责命名（`config`、`store`，后续 `objstore`），不建 `common`、`util`、`platform` 泛称包。

## 9. 远期扩展点（MVP 不提前实现）

| 组件 | 接入位置 | 改动范围 |
| :--- | :--- | :--- |
| Redis 缓存 / 会话 | `internal/cache` 或 `auth` 内部 | `works` 读接口加缓存并在写成功后失效；`main.go` 组装 |
| 异步任务队列 | 新入口 `cmd/jobrunner` + `internal/jobs` | 优先采用基于 PostgreSQL 的队列（如 River），保证任务投递与业务写入同事务 |
| 独立搜索引擎 | `internal/search` | `works` 写入后同步索引，列表检索切换搜索引擎 |
| 虚拟资源文件系统 | `works` 内新增 `ResourceFileSet` / `ResourceFile` | 新增表与查询，`download_mirrors` 增加 `file_set_id` 外键，同步放宽 `url`/`files` 入口互斥 CHECK 并校验文件包与分流归属同一 Release |

## 10. 仍待与前端一起拍板的事项

- **前后端接口契约同步方式**：手写 OpenAPI 生成 Go DTO 与 TypeScript 类型，或由 Go 结构体生成 TS 类型，在前端工程初始化阶段一并确定。
