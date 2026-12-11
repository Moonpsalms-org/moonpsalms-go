import { defineConfig } from 'vitepress'

export default defineConfig({
  lang: 'zh-CN',
  title: 'Moonpsalms-go',
  description: 'Moonpsalms-go 项目文档',
  cleanUrls: true,
  lastUpdated: true,
  markdown: {
    lineNumbers: true
  },
  themeConfig: {
    siteTitle: 'Moonpsalms-go',
    nav: [
      { text: '首页', link: '/' },
      { text: '架构现状', link: '/architecture' },
      { text: '本地开发', link: '/development' },
      { text: 'MVP 路线图', link: '/roadmap/mvp-scope' },
      { text: 'ADR', link: '/adr/' },
      { text: '远期归档', link: '/archive/prd' }
    ],
    sidebar: [
      {
        text: '活体现状（As-Built）',
        items: [
          { text: '文档首页', link: '/' },
          { text: '后端架构现状', link: '/architecture' },
          { text: '本地开发与测试指南', link: '/development' },
          { text: '离线导入暂存管道', link: '/staging-pipeline' }
        ]
      },
      {
        text: 'MVP 路线图',
        items: [
          { text: 'MVP 施工规范', link: '/roadmap/mvp-scope' }
        ]
      },
      {
        text: '架构决策记录（ADR）',
        collapsed: true,
        items: [
          { text: 'ADR 目录', link: '/adr/' },
          { text: 'ADR-001 Work 核心实体', link: '/adr/001-use-work-as-core-entity' },
          { text: 'ADR-002 资源模型拆分', link: '/adr/002-separate-work-release-and-download-mirror' },
          { text: 'ADR-003 状态维度', link: '/adr/003-use-separated-state-dimensions' },
          { text: 'ADR-004 对象存储媒体', link: '/adr/004-store-media-in-object-storage' },
          { text: 'ADR-005 外部来源引用', link: '/adr/005-use-external-source-ref' },
          { text: 'ADR-006 混合后台入口', link: '/adr/006-use-hybrid-admin-entry-for-publishing' },
          { text: 'ADR-007 Go Gin 后端', link: '/adr/007-use-go-gin-for-backend-api' },
          { text: 'ADR-008 Next.js 前端', link: '/adr/008-use-nextjs-react-for-frontend' },
          { text: 'ADR-009 sqlc pgx 数据访问', link: '/adr/009-use-sqlc-pgx-for-data-access' },
          { text: 'ADR-010 后端分层与导入契约', link: '/adr/010-backend-layered-architecture-and-import-contract' },
          { text: 'ADR-011 BIGINT 主键与作品短码', link: '/adr/011-use-bigint-ids-and-base36-work-slugs' }
        ]
      },
      {
        text: '远期蓝图归档（冻结参考）',
        collapsed: true,
        items: [
          { text: '产品需求文档（PRD）', link: '/archive/prd' },
          { text: '技术栈 RFC', link: '/archive/tech-stack-rfc' },
          { text: '领域模型设计', link: '/archive/design/DOMAIN_MODEL' },
          { text: '资源模型设计', link: '/archive/design/RESOURCE_MODEL' },
          { text: '虚拟资源文件系统', link: '/archive/design/VIRTUAL_RESOURCE_FILESYSTEM' },
          { text: '后台发布工作流', link: '/archive/design/PUBLISHING_WORKFLOW' },
          { text: '媒体资源设计', link: '/archive/design/MEDIA_ASSET' },
          { text: '外部元数据导入', link: '/archive/design/METADATA_IMPORT' },
          { text: '个人开发者工作流', link: '/archive/planning/SOLO_DEV_WORKFLOW' },
          { text: '项目规划备忘录', link: '/archive/planning/PROJECT_NOTES' },
          { text: '待专项评估问题', link: '/archive/planning/TODO_POINT' }
        ]
      }
    ],
    outline: {
      level: [2, 3],
      label: '本页目录'
    },
    docFooter: {
      prev: '上一页',
      next: '下一页'
    },
    lastUpdated: {
      text: '最后更新',
      formatOptions: {
        dateStyle: 'medium',
        timeStyle: 'short'
      }
    },
    darkModeSwitchLabel: '外观',
    sidebarMenuLabel: '菜单',
    returnToTopLabel: '回到顶部',
    langMenuLabel: '切换语言',
    search: {
      provider: 'local',
      options: {
        locales: {
          root: {
            translations: {
              button: {
                buttonText: '搜索文档',
                buttonAriaLabel: '搜索文档'
              },
              modal: {
                noResultsText: '没有找到结果',
                resetButtonTitle: '清除搜索',
                footer: {
                  selectText: '选择',
                  navigateText: '切换',
                  closeText: '关闭'
                }
              }
            }
          }
        }
      }
    }
  }
})
