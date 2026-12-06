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

# 运行 PostgreSQL 集成测试（使用 postgres18/moon 隔离临时 schema）
test-integration:
    python3 scripts/dev-postgres.py go test -tags=integration ./test/integration/... -v -count=1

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

# 执行本地开发库 moon 迁移
migrate:
    python3 scripts/dev-postgres.py go run ./cmd/server migrate

# 启动本地 Go API 服务
dev:
    python3 scripts/dev-postgres.py go run ./cmd/server serve

# 导入本地样本 JSONL（纯 DB）
import file='data/exports/mvp_sample_v2.jsonl':
    python3 scripts/dev-postgres.py go run ./cmd/importer --file {{file}} --sync-media=false
