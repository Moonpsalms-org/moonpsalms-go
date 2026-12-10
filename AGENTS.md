先阅读 ~/AGENTS.md 导入其规则

# Moonpsalms-go 项目代理规范

本文件细化本仓库的架构边界、范围纪律、实施计划与设计审阅、测试约定、提交与代码规范及文档治理；与 `~/AGENTS.md` 冲突时遵循上级规则。

## 架构边界与数据契约

本项目为模块化单体（Go + Gin + sqlc + pgx + PostgreSQL，配合 Node.js 离线暂存管道与 VitePress 文档站），不作为外部 Go 库对外提供 API 稳定性承诺，核心护栏位于内部依赖与持久化契约（现状见 `docs/architecture.md`，待建规格见 `docs/roadmap/upcoming-slices.md` 与 `docs/adr/010-backend-layered-architecture-and-import-contract.md`）：

- **单向依赖**：传输/入口层（`httpapi`、`importer`）→ 业务层（`works`、`media`、`auth`、`metadata`）→ `store` / `objstore`。`cmd/server` 不引用 `internal/importer`；`*gin.Context` 不越过 `httpapi`。
- **写路径收口**：所有主库写操作经过业务层；`httpapi` 与 `importer` 不直接调用 `store` 执行写入。跨表事务统一经 `store.WithTx` 控制。
- **显式组装与按需抽象**：依赖在 `cmd/*/main.go` 显式注入，不使用全局变量、`init()` 副作用或 DI 框架；不为单一实现预先抽象接口，仅在需要解耦测试或边界时按调用方定义小接口（如 `httpapi.Pinger`）。
- **sqlc 生成代码**：不手工编辑 `internal/store/` 中由 sqlc 生成的文件（手写代码如 `pool.go`、`tx.go`、`migrate.go` 等非生成文件）。修改 `db/migrations/` 或 `db/queries/` 后必须运行 `just sqlc` 重新生成并纳入同一提交。
- **核心业务不变量**：修改导入契约（JSONL `schema_version`、`content_hash` 跨语言哈希）、`locked_fields` 人工编辑保护、软删墓碑语义或已公开作品守卫时，同步核验 `docs/architecture.md`（或 `docs/roadmap/upcoming-slices.md`）与跨层集成测试。

## 范围纪律

- 严守 `docs/roadmap/mvp-scope.md` 边界，不顺手实现 Icebox/Post-MVP 能力（如 Redis、异步任务队列、独立搜索引擎、用户投稿等）。
- 非当前任务明确要求的重构、依赖升级或文档改写另行处理，不搭车混入。

## 实施计划与设计审阅

- 实施计划面向项目所有者的设计决策与方案审阅，优先说明目标、预期效果、核心设计、架构边界、工程变更、风险及验收标准，不默认展开代码级施工细节。
- 使用自然语言描述对象、行为、职责、约束及结果。仅在明确技术契约、架构边界或关键风险时引用必要的模块名、接口名、配置项和源码入口；不大量罗列函数、变量、内部字段、文件路径或伪代码。
- 明确披露相对于当前项目基线的工程变更，包括新增或移除的内部模块、第三方直接依赖、开发工具、运行服务、外部基础设施及数据模型变更，并说明引入原因、必要性和维护成本。区分运行时依赖、开发依赖与测试依赖，以及已批准事项与本次新提议。
- 优先复用现有架构、标准库及既有依赖，不为局部需求引入通用框架、额外抽象或基础设施。存在明显更简单的方案时，说明取舍依据。
- 说明具有实际影响的安全、数据一致性、并发、兼容性、性能、部署和维护风险，以及对应防护措施、验证方式和剩余风险；不罗列与任务无关的通用风险，不作未经验证的安全保证。
- 对需要用户决定的架构变更、重要依赖引入、业务规则变化、破坏性数据操作及范围扩张，集中说明待决策事项并取得相应授权；已批准的事项不重复确认。普通实现细节由 Agent 在既定边界内自主决定。
- 复杂任务采用分层计划：正文保留设计审阅所需信息，具体施工步骤、函数设计、测试矩阵等技术细节按需放入独立章节或附录。简单任务直接说明方案及验证方式，不机械套用完整模板。
- 验收标准以可观察的行为和可执行的验证为依据，明确完成条件及未验证边界，不以代码编写完成代替功能验收。
- 正式交付说明沿用上述信息优先级，重点报告实际效果、设计偏差、工程变更、验证结果及剩余风险，不逐项复述代码实现。

## 提交规范

- 提交标题沿用仓库现有的 Conventional Commits 格式：`type(scope): short description` 或 `type: short description`。
  - 常用 `type`：`feat`、`fix`、`refactor`、`perf`、`test`、`docs`、`chore`。
  - 常用 `scope`：`works`、`importer`、`httpapi`、`store`、`db`、`media`、`auth`、`metadata`、`staging`、`scripts`、`docs`、`web`、`deploy`。
- 每次提交保持小而聚焦，独立可编译并通过对应测试（先提交复现缺陷的测试、下一提交修复缺陷的情况除外）。
- 涉及 `db/migrations/` 或 `db/queries/` 的提交，须同步包含 `just sqlc` 生成的 `internal/store/` 变更；伴随行为、契约或切片落地的文档更新与对应代码、测试纳入同一原子提交，纯文档修订使用独立的 `docs` 提交。
- 必要的前置重构与功能变更拆分为独立提交；大改动按端到端垂直切片分步落地。
- 不将无关的本地工作区改动或被忽略的本地数据（如 `.env`、`data/`、`TODOs.md*`）混入提交。

## 测试规范

- 修复缺陷须补充能够复现该缺陷的测试；新增行为、业务规则或对外端点须补充单元测试或集成测试。
- 测试数据尽量贴近真实场景；解析与导入单测使用仓库内版本化夹具（如 `internal/importer/testdata/golden_v1.jsonl`），不依赖被 `.gitignore` 忽略的 `data/` 文件。
- 优先通过导出 API 验证行为；跨层测试置于 `test/integration/` 并使用 `package integration_test`。
- 断言验证错误语义而非脆弱文案：错误检查优先使用 `errors.Is` / `errors.As` 匹配 sentinel error 或错误类型；失败输出清晰的 `got` / `want` 差异，不依赖 map 遍历顺序或不稳定序列化输出。
- 优先向现有表驱动测试（table-driven tests）追加用例，必要时将重复测试重构为表驱动测试，而非复制新的测试函数。
- 子测试（`t.Run`）内联写在父测试函数中；仅当初始化或断言在多处真正复用时提取 `t.Helper()` 辅助函数，不为减少缩进而拆分一次性子测试。
- 严格区分双层测试边界：
  - **单元测试**（包内 `*_test.go`）：零外部依赖，克隆仓库即可通过，执行 `just test`（`go test ./... -count=1`）；涉及并发、HTTP 中间件、连接池或共享状态时补跑 `just test-race`（`go test -race ./... -count=1`）。
  - **PostgreSQL 集成测试**（`test/integration/`，带 `//go:build integration`）：通过 `just test-integration` 运行，通过 `DATABASE_URL` 连接 PostgreSQL 并在独立临时 schema 中执行 `goose` 迁移与自动清理，不污染公共样本数据。
- 修改 `scripts/staging/` 下离线管道脚本时，运行对应的 Node.js 验证脚本（如 `test-units-idempotency.mjs`、`test-pipeline-e2e.mjs`）。

## 代码风格与静态检查

- Go 代码遵循 [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments) 与 [Go: Best Practices for Production Environments（Formatting and Style）](https://peter.bourgon.org/go-in-production/#formatting-and-style)。
- **现代 Go 写法**：以 `go.mod` 当前 Go 版本为基准，优先使用现代语法与标准库（`any`、`slices`/`maps`、`errors.Is`/`As`、`log/slog`、`for range` 等），不写兼容旧 Go 版本的样板代码。
- **错误与并发边界**：
  - 错误只处理一次：要么补充上下文向上返回，要么记录日志并收口处理，不同时既打日志又返回；不静默忽略错误。
  - `context.Context` 始终作为首个参数向下透传，不存进 struct 字段；数据库查询、外部 HTTP 请求与对象存储调用必须受 `ctx` 取消与超时约束。
  - 启动的 goroutine 必须有明确的停止信号与等待回收机制，不创建无人回收的后台 goroutine。
- 关键前提条件与假设须显式说明；接口或导出类型的语义契约（并发、事务、生命周期、所有权等）写在类型或接口定义处，而非只写在具体实现中。
- 为公开接口、非自解释的导出类型/函数及关键不变量编写清晰的 doc comment，避免为自解释构造函数或字段编写复读式注释；英文注释首字母大写并以句号结尾，中文注释遵循正常标点规范。
- 提交 Go 代码前按改动范围运行 `just check`（`gofmt` 严格格式校验与 `go vet ./...`）和对应测试；优先修复静态检查告警而非屏蔽。

## 性能变更

- 不在无实测依据下为猜测的瓶颈做过早优化或提前引入缓存与中间件。
- 明确以性能优化为目标的改动，须使用 `go test -count=6 -benchmem -bench . <pkg>`（或 SQL `EXPLAIN ANALYZE`）记录修改前后对比数据，并在提交说明或结果汇报中给出实测依据；若部分场景出现回退，须说明原因或修复。

## 本地数据库与环境变量安全

- Go 进程直接读取操作系统环境变量，代码内不自动加载 `.env`；本地开发在仓库根目录配置 `.env`（已被 `.gitignore` 忽略），由 `just`（`set dotenv-load`）或 IDE 运行配置注入 `DATABASE_URL` 等环境变量。
- 不主动读取或打印 `.env`，不得将真实连接串或凭据写入命令行参数、代码、日志或文档；新增环境变量须同步更新 `.env.example`（仅填占位值）。

## 文档治理与同步

- **生命周期分区与单一事实源（SSOT）**：行为、范围、数据模型或工程契约变更时，按分区维护唯一事实源；常规需求检索与开发默认排除 `docs/archive/` 冻结归档区，不读取也不修改其中内容：
  - 数据库精确表结构：`db/migrations/*.sql`（Markdown 文档仅解释跨表约束与非直观设计意图，不抄写全量列定义）
  - 包内职责与接口调用契约：`internal/<pkg>/doc.go` 及导出类型注释
  - 已落地跨包架构与全局不变量：`docs/architecture.md`
  - 本地开发、迁移与测试指南：`docs/development.md`（根目录 `README.md` 仅保留顶层概览与快捷入口）
  - 离线暂存库与 JSONL 线格式契约：`docs/staging-pipeline.md`
  - MVP 边界与待建后端切片规格：`docs/roadmap/mvp-scope.md`、`docs/roadmap/upcoming-slices.md`
  - 关键架构决策：`docs/adr/`（仅记录单点技术取舍与代价，不写成巨型实现规格书；已接受的 ADR 保持冻结，推翻决策时新增 ADR 声明取代关系，不回改历史记录）
- **迁入即剪除（Promote & Prune）**：待建切片编码合并时，将其长期边界与业务不变量提炼并入 `docs/architecture.md`，并在同一提交中从 `docs/roadmap/upcoming-slices.md` 删除已落地章节；全部待建切片落地后删除 `upcoming-slices.md`。
- **颗粒度与术语绑定**：`docs/` 聚焦业务规则、跨包边界、事务锁序（如写操作先 `FOR UPDATE` 锁 `works` 行）、状态枚举、求值依赖拓扑与外部协议示例；目录结构停在包级，不罗列普通 `.go` 实现文件清单与私有辅助函数。领域概念统一采用「中文名称 + 首次绑定持久化/协议原名」（如“字段锁（`locked_fields`）”），不使用多套同义词。
- **链接与源码定位格式（适配 VitePress）**：`docs/` 内跨文档互链统一使用相对 Markdown 链接；指向仓库源码、SQL 或脚本时统一使用仓库根相对路径的行内代码（如 `` `internal/works` ``、`` `db/migrations/00001_init.sql` ``），禁止编写跨出 `docs/` 的 Markdown 相对链接或绑定易失效的源码行号。
- **构建校验**：修改 `docs/` 下的文档或导航配置后，运行 `just docs::build` 校验 VitePress 静态构建与站内链接零死链通过。
