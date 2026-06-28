# ADR-007: 使用 Go 和 Gin 构建后端 API

## Status

Accepted

## Context

项目已经确定采用前后端分离。后端需要承担作品、资源发布项、下载分流、媒体上传、外部数据导入、发布校验和后台维护等核心业务。

候选 Go Web 框架包括 Chi、Gin、Echo 和 Fiber。Chi 更贴近 `net/http`，适合学习原生 Go Web 思维；Gin 资料更多，生态成熟，也更接近国内常见 Go Web 技术栈；Echo 功能完整但没有明显压倒性优势；Fiber 基于 fasthttp，不是标准 `net/http` 栈，当前项目没有为极限性能承担额外兼容心智的必要。

本项目同时是个人学习项目。选择技术栈时需要兼顾长期工程质量、学习收益和未来迁移到常见工作技术栈的成本。

## Decision

后端 API 使用 Go + Gin。

约定：

- Gin 只作为 HTTP 层框架。
- 业务逻辑不得直接依赖 `gin.Context`。
- 代码分层优先采用 handler、service、query / repository。
- handler 负责请求解析、响应、鉴权上下文提取。
- service 负责发布校验、状态流转、删除拦截、批量维护等业务规则。
- query / repository 负责数据库访问。

## Consequences

好处：

- 更贴近国内常见 Go Web 栈，降低学习迁移成本。
- 资料、示例和社区经验较多，适合 Go 后端初学阶段。
- Gin 内置的路由、中间件、binding、validation、recovery 能覆盖 MVP 需要。

代价：

- 相比 Chi，代码更容易被框架上下文侵入。
- 需要主动约束分层，避免把业务逻辑写进 handler。
- 如果未来切换到 Chi 或标准 `net/http`，handler 层需要改动。

## References

- [技术栈 RFC](../decisions/TECH_STACK_RFC.md)
- [MVP 范围](../product/MVP_SCOPE.md)
