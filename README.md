# Moonpsalms-go

面向二次元游戏内容的资源分享站（Go + Gin + sqlc + pgx + PostgreSQL）。

## 目录结构

```text
├── cmd/
│   ├── server/          # 在线服务（serve / migrate）
│   └── importer/        # 离线 JSONL 幂等入库 CLI
├── internal/
│   ├── works/           # 核心业务（作品、发布项、分流、字段锁、导入编排）
│   ├── importer/        # JSONL v1.0 DTO、校验与跨语言哈希（含 testdata/）
│   ├── httpapi/         # Gin 路由与中间件（仅 HTTP 接入）
│   ├── store/           # sqlc 生成代码 + pool.go / tx.go / migrate.go
│   └── config/          # LoadBase / LoadServer 环境配置与 slog 初始化
├── db/
│   ├── migrations/      # goose 版本化 SQL 迁移（嵌入二进制）
│   ├── queries/         # sqlc 查询源文件
│   └── README.md        # 本地 postgres18/moon 连接说明
├── test/
│   └── integration/     # 跨层 PostgreSQL 集成测试（//go:build integration）
├── scripts/             # 离线数据采集与暂存库管道脚本
└── docs/                # VitePress 项目文档与 ADR
```

## 测试约定

- **包内 `*_test.go`**：纯单元测试，遵循 Go 标准与源码同包放置，不依赖数据库或被 `.gitignore` 忽略的本地文件，`just test`（`go test ./...`）在克隆仓库后可直接通过。
- **`test/integration/`**：跨层 PostgreSQL 集成测试，通过 `//go:build integration` 与单测隔离，使用独立临时 schema 运行并自动清理，执行 `just test-integration`。

## 常用开发命令

```sh
just test              # 运行全部单元测试
just test-race         # 运行带竞态检测的单元测试
just test-integration  # 通过 DATABASE_URL 连接 PostgreSQL，在临时 schema 中运行测试
just check             # 检查 gofmt 与 go vet
just build             # 编译 server 与 importer 到 bin/
just clean             # 清理 bin/ 编译产物
just sqlc              # 重新生成 internal/store
just migrate           # 迁移本地开发库 moon
just import            # 幂等导入 28 条样本数据
just dev               # 启动本地服务（GET /healthz）
just docs::dev         # 启动文档站预览
```

环境变量模板见 [.env.example](./.env.example)，本地数据库连接与排错见 [db/README.md](./db/README.md)，MVP 架构定稿见 [docs/drafts/BACKEND_ARCHITECTURE.md](./docs/drafts/BACKEND_ARCHITECTURE.md)。
