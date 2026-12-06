-- +goose Up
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
    work_id         UUID REFERENCES works(id) ON DELETE SET NULL, -- 取消级联删除，保留对象存储清理账本
    role            TEXT NOT NULL CHECK (role IN ('cover', 'banner', 'screenshot', 'body')),
    storage_key     TEXT NOT NULL UNIQUE,                   -- works/<work_id>/<media_id>.<ext>
    content_type    TEXT NOT NULL,
    size_bytes      BIGINT NOT NULL CHECK (size_bytes >= 0),
    width           INT,
    height          INT,
    sha256          TEXT,
    safety_level    TEXT NOT NULL DEFAULT 'unrated'
                    CHECK (safety_level IN ('safe', 'suggestive', 'explicit', 'unrated')),
    lifecycle_state TEXT NOT NULL DEFAULT 'staged'
                    CHECK (lifecycle_state IN ('pending', 'staged', 'active', 'orphaned', 'deleting', 'deleted')),
    origin          TEXT NOT NULL DEFAULT 'manual'
                    CHECK (origin IN ('import', 'manual')),
    source_url      TEXT,                                   -- 外部候选图原始安全 URL，用于重跑导入去重
    source_provider TEXT,                                   -- nextmoe / vndb / bangumi
    sort_order      INT NOT NULL DEFAULT 0,
    created_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    updated_at      TIMESTAMPTZ NOT NULL DEFAULT NOW(),
    deleted_at      TIMESTAMPTZ,
    UNIQUE (work_id, id),
    CHECK (work_id IS NOT NULL OR lifecycle_state IN ('orphaned', 'deleting', 'deleted'))
);

-- 包含软删墓碑：普通删图保留 work_id 防止重跑导入重新抓取；仅整部作品硬删才解绑 work_id
CREATE UNIQUE INDEX media_assets_work_source_url_uq
    ON media_assets (work_id, source_url)
    WHERE work_id IS NOT NULL AND source_url IS NOT NULL;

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

-- 6. 用户账号表（MVP 仅通过 server create-admin 创建 admin 角色，不开放注册）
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

-- +goose Down
DROP TABLE sessions;
DROP TABLE users;
DROP TABLE external_source_refs;
ALTER TABLE works DROP CONSTRAINT works_cover_media_id_fkey;
DROP TABLE media_assets;
DROP TABLE download_mirrors;
DROP TABLE resource_releases;
DROP TABLE works;
