# 本地后端开发

数据库迁移由 `cmd/server migrate` 显式执行；当前离线导入只写数据库，首次导入的作品和资源均为 `draft`。

## postgres18 本地连接

开发库为 Docker 容器 `postgres18` 中的 `moon`，宿主端口为 `127.0.0.1:5432`，现有登录角色为 `root`。容器内 Unix socket 使用 `trust`，宿主 TCP 连接使用 `scram-sha-256`，客户端需要填写该角色已有的本地密码。

可使用受控运行器执行命令；它只在进程内存中读取容器已有的登录配置，将带凭据的 `DATABASE_URL` 通过环境变量传给子进程，不打印或保存凭据，也不读取 `.env`：

```sh
python3 scripts/dev-postgres.py go run ./cmd/server migrate
python3 scripts/dev-postgres.py go run ./cmd/importer --file data/exports/mvp_sample_v2.jsonl --sync-media=false
python3 scripts/dev-postgres.py go run ./cmd/server serve
```

运行器只应用于可信命令；子进程不得打印环境变量。直接配置 Go 进程时，环境变量结构参见根目录 `.env.example`：

```text
DATABASE_URL=postgres://root:REPLACE_WITH_LOCAL_PASSWORD@127.0.0.1:5432/moon?sslmode=disable
HTTP_ADDR=:8080
LOG_LEVEL=info
```

将密码中的特殊字符做 URL 编码，通过本地受控环境配置注入 `DATABASE_URL`，随后执行 `go run ./cmd/server migrate`、`go run ./cmd/server serve` 或 `go run ./cmd/importer`。程序直接读取进程环境变量，不自动加载 `.env`。不要将真实连接串放进命令行参数、版本库或日志。

CLI 可直接使用容器内的无密码 Unix socket：

```sh
docker exec -it postgres18 psql -U root -d moon
```

宿主已安装 `psql` 时，可让它交互提示输入密码，避免在参数中传密码：

```sh
psql -h 127.0.0.1 -p 5432 -U root -d moon -W
```

DataGrip、DBeaver、TablePlus、pgAdmin 等客户端填写 Host `127.0.0.1`、Port `5432`、Database `moon`、User `root`、SSL `disable`，密码使用本地已有值。该方案复用现有开发角色；部署环境应另外配置业务库角色。

## 验证与代码生成

```sh
# 仅运行纯单元测试（零外部依赖，无跳过）
just test

# 对 moon 执行跨层 PostgreSQL 集成测试；各用例在独立临时 schema 中运行并自动清理
just test-integration

# 重新生成 sqlc 代码（临时工具执行，不加入运行时依赖）
just sqlc

curl --fail http://127.0.0.1:8080/healthz
```

`/healthz` 在数据库可达时返回 `200`，连接失败时返回 `503`。服务收到 `SIGINT` 或 `SIGTERM` 后最多等待 10 秒完成 HTTP 优雅退出。

结构化导入报告包含 `total`、`created`、`updated`、`unchanged`、`skipped_tombstones`、`skipped_rows`、`failed` 和逐行明细；重跑完全一致的数据时跳过 `updated_at` 刷新并计入 `unchanged`。`skipped_tombstones` 按实体计数，`skipped_rows` 仅统计作品墓碑导致的整行跳过，资源或分流墓碑记入该行的 `skipped`。单行失败会回滚该行事务，继续处理后续行，最终以非零退出码提示失败；报告中的 `review_basis` 用于追溯。

28 条真实样本连续导入两次后，应有 28 条作品、28 条资源、28 条分流（其中 8 条多卷）和 628 条外部引用；重跑保留稳定 ID、人工字段与墓碑。当前 `--sync-media` 默认关闭，传 `true` 会明确报错；媒体转存、登录、发布和业务 API 尚未实现。
