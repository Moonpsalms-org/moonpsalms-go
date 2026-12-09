set dotenv-load

# 查看可用命令
default:
    @just --list --list-submodules

# 文档站命令
mod docs 'docs/justfile'

# 运行纯单元测试（零外部依赖）
test:
    go test ./... -count=1

# 运行带竞态检测的单元测试
test-race:
    go test -race ./... -count=1

# 运行 PostgreSQL 集成测试（通过 DATABASE_URL 连接，在临时 schema 中隔离）
test-integration:
    go test -tags=integration ./test/integration/... -v -count=1

# 静态检查与格式校验
check:
    @unformatted="$(gofmt -l cmd db internal test)"; if [ -n "$unformatted" ]; then printf '%s\n' "$unformatted"; exit 1; fi
    go vet ./...
    go vet -tags=integration ./test/integration/...

# 编译二进制产物到 bin/
build:
    mkdir -p bin
    go build -trimpath -o bin/server ./cmd/server
    go build -trimpath -o bin/importer ./cmd/importer

# 清理编译产物
clean:
    rm -rf bin

# 重新生成 sqlc 数据访问代码
sqlc:
    go run github.com/sqlc-dev/sqlc/cmd/sqlc@v1.31.1 generate

# 根据 OpenAPI 契约重新生成 HTTP DTO（不生成服务端路由）
api-generate:
    go run github.com/oapi-codegen/oapi-codegen/v2/cmd/oapi-codegen@v2.9.0 -config api/oapi-codegen.yaml api/openapi.yaml

# 执行本地开发库 moon 迁移
migrate:
    go run ./cmd/server migrate

# 启动本地 Go API 服务
dev:
    go run ./cmd/server serve

# 导入本地样本 JSONL（纯 DB）
import file='data/exports/mvp_sample_v2.jsonl':
    go run ./cmd/importer --file {{file}} --sync-media=false
