# ADR-008: 使用 Next.js 和 React 构建前端

## Status

Accepted

## Context

项目采用前后端分离。前台需要首页、频道页、作品详情页、图库、资源区、下载分流展示、SEO、Open Graph 和 NSFW noindex 等能力。后台需要处理作品编辑、媒体管理、资源发布项维护、分流批量操作和状态反馈。

候选方案包括 Next.js / React、Nuxt / Vue 和纯 Vite SPA。Vue / Nuxt 学习曲线较友好，也具备 SSR 能力；React / Next.js 的生态、资料密度、组件库、AI agent 支持和同类项目参考更强。纯 SPA 对资源站公开页面的 SEO 和分享预览不够理想。

## Decision

前端使用 Next.js + React + TypeScript。

约定：

- 前台公开页面需要 SSR 或服务端可控渲染。
- 后台管理页面可以使用 CSR 或混合渲染，不强制 SSR。
- 前端通过 Go API 读取和维护数据。
- 前台需要支持标题、简介、封面、Open Graph、noindex 等 SEO / 合规控制。

## Consequences

好处：

- 适合资源站公开页面的 SEO、详情页和频道页。
- React / Next.js 生态成熟，AI agent 生成和排错资料更多。
- 与 TouchGal / OtoAme 等参考项目的技术方向更接近。
- TypeScript 可以提升前端接口和表单代码的可维护性。

代价：

- 需要同时维护 Go 后端和 TypeScript 前端两套工程。
- React / Next.js 有学习成本，尤其是 server / client component 边界。
- 前后端接口契约需要额外维护。

## References

- [技术栈 RFC](../decisions/TECH_STACK_RFC.md)
- [MVP 范围](../product/MVP_SCOPE.md)
