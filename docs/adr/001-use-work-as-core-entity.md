# ADR-001: 使用 Work 作为核心作品实体

## Status

Accepted

## Context

项目目标是建设一个 ACG 游戏资源分享站。第一版重心是 Galgame / VN 和 RPG，但未来可能扩展到 SLG、ACT、OST、ASMR、books、资料集、工具、MOD、存档等内容。

如果核心实体命名为 `Game`、`VisualNovel` 或 `Patch`，会把模型锁死在某一类内容上。参考对象 TouchGal 有补丁站演进历史，命名上存在 `patch` 一类历史包袱，本项目不希望继承这种约束。

曾评估过 `ACGWork`、`Artifact` 等名称。`ACGWork` 迁移性较差，`Artifact` 更容易和构建产物、上传文件、下载包等工程语义冲突。

## Decision

使用 `Work` 作为核心领域实体名，面向用户解释为“作品 / 内容主体”。

约定：

- 前台和后台文案优先使用“作品”，在具体场景可使用“游戏”“资源”“下载”等更贴近用户动作的文案。
- 代码和架构文档使用 `Work`。
- `Work` 只表示领域实体。
- 异步任务、后台任务、工作流不得使用 `work*` 词根，应使用 `Job`、`Task`、`Workflow` 等明确命名。
- `Artifact` 不作为核心作品实体名，后续如需要可用于文件产物、上传产物、构建产物或对象存储文件等更底层概念。

## Consequences

好处：

- 能覆盖 Galgame、VN、RPG、SLG、音声、漫画、设定集、资料集等内容主体。
- 前台“作品”文案和后端 `Work` 概念可以自然对应。
- 后续业务扩展时不需要重命名核心实体。

代价：

- `Work` 在工程语境中容易和 worker、workflow、work item 等词产生联想，因此需要命名约束。
- 具体代码包名 / 模块名仍需后续评估，不应因为领域实体叫 `Work` 就直接确定包名。

## References

- [领域模型设计](../design/DOMAIN_MODEL.md)
