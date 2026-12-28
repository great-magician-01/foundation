# Foundation × Front-line 个人智能新闻系统整体方案

> 文档版本：v1.4  
> 文档日期：2026-12-26  
> 当前阶段：需求与方案设计  
> 实施状态：尚未开始应用编码；已完成两套前端高保真设计原型

## 1. 项目背景

本项目由两个独立部署、通过 API 协作的应用组成：

- **Foundation**：部署在本地 NAS，负责搜索、正文抓取、AI 整理、内容留档、定时调度和云端同步。
- **Front-line**：部署在云服务器，负责每日阅读、历史归档、划词关注和关注管理。

系统目标不是简单地定时调用一次大模型，而是形成一条可持续运行的个人新闻生产与兴趣反馈闭环：

```text
本地 NAS 生产新闻
  → 云端发布每日新闻包
  → 用户阅读并划词
  → 云端保存一次性或持续关注意图
  → NAS 在下一次任务中拉取关注项
  → 追加搜索并生成追踪结果
  → 结果回到云端，关联原划词
```

## 2. 建设目标

1. 每天自动生成 AI、ACG 等分类的最新新闻简报与详细整理。
2. 搜索优先使用 Tavily 的可用额度，额度耗尽后切换到 DeepSeek 独立 Search/Fetch API。
3. 无论搜索来自哪个服务，都进入统一的清洗、去重、引用和生成流程。
4. 原始搜索响应与抓取正文保存在本地 NAS；云端只接收阅读所需的 AI 整理与来源信息。
5. 云端支持按日期阅读、查看详细内容、追溯来源和划词关注。
6. 每条划词可选择“次日了解一次”或“持续关注”，并允许补充具体问题。
7. 持续关注只推送实质新进展，不通过改写旧内容制造重复更新。
8. 任务可重试、上传可幂等、漏跑可补执行，云端故障不会导致本地成果丢失。

## 3. 已确认的关键决策

| 决策项 | 已确认方案 |
| --- | --- |
| 本地项目 | `F:/projects/foundation`，Docker 部署在本地 NAS |
| 云端项目 | `F:/projects/front-line`，部署在云服务器 |
| AI 服务 | 目前定位 DeepSeek，模型名称配置化 |
| 搜索优先级 | 有 Tavily Key 且额度可用时优先 Tavily |
| Tavily 额度耗尽后的方案 | 使用 DeepSeek 独立 Search/Fetch API |
| 是否采用 DeepSeek 对话式联网工具作为降级方案 | 否；本方案选择独立 Search/Fetch API |
| 搜索与写作关系 | 分离；先统一检索，再调用 DeepSeek 整理写作 |
| 云端详细内容 | AI 详细整理与来源链接，不展示抓取的网页全文 |
| 原始正文 | 可保存在 NAS，作为核查和重新生成依据 |
| 划词关注周期 | 每条可选择一次性或持续关注 |
| 持续关注管理 | 支持查看、暂停、恢复和取消 |
| NAS 公网暴露 | 不要求；由 NAS 主动访问云端 |
| 云端使用方式 | 默认单用户，但仍需要登录与服务端接口鉴权 |
| 核心技术栈 | 两端均为 Go + React/TypeScript/Vite；前端构建产物由 Go 后端托管 |
| 自有接口 HTTP 方法 | 仅 GET 与 POST；GET 严格只读，POST 用于创建、命令和状态变更 |

## 4. 范围边界

### 4.1 首版范围

- AI 与 ACG 两个普通新闻分类。
- 每日新闻包、分类简报、事件级详细整理和结构化来源。
- Tavily 与 DeepSeek 搜索适配、额度判断、有限重试和降级。
- 本地原始材料、生成结果、运行记录和上传队列。
- 云端日期列表、阅读页、划词关注、关注管理和历史归档。
- 一次性关注与持续关注。
- 单用户登录、内部 API 鉴权、基础运行日志和故障恢复。
- Docker 部署及必要的健康检查。

### 4.2 首版不做

- 多用户组织、权限矩阵和公开注册。
- 复杂推荐算法、自动无限扩展主题和社交功能。
- 向量数据库、Elasticsearch、Redis、消息队列和 Kubernetes。
- 通用 Agent 插件平台或复杂工作流编排器。
- 云端原文全文转载。
- 移动原生应用。

首版以可靠闭环为优先，不以技术组件数量为目标。

## 5. 总体架构

```text
┌──────────────────────────── 本地 NAS ────────────────────────────┐
│ Foundation                                                     │
│                                                                │
│ 定时调度                                                        │
│   → 关注项拉取                                                  │
│   → 搜索计划                                                    │
│   → Tavily Search / Extract                                    │
│      └─ 额度耗尽或符合降级条件 → DeepSeek Search / Fetch        │
│   → 内容规范化、筛选、去重                                      │
│   → DeepSeek 模型生成简报与详细整理                              │
│   → 引用校验、版本化保存                                        │
│   → 本地上传队列                                                │
│                                                                │
│ 本地保存：原始响应、正文、生成内容、调用记录、运行日志            │
└──────────────────────────────┬─────────────────────────────────┘
                               │ HTTPS + 服务端鉴权
                               │ 上传新闻包 / 发布版本 / 拉取与确认关注
┌──────────────────────────────┴─────────────────────────────────┐
│ 云服务器                                                       │
│ Front-line                                                     │
│                                                                │
│ 每日阅读 / 历史归档 / 来源展示                                  │
│ 划词与备注 / 一次性或持续关注 / 暂停、恢复、取消                 │
│ 关注任务生成 / NAS 拉取 / 执行结果确认                           │
│                                                                │
│ 云端保存：发布内容、来源索引、划词、关注意图、执行记录            │
└────────────────────────────────────────────────────────────────┘
```

### 5.1 数据所有权

| 数据 | 权威数据源 | 另一端用途 |
| --- | --- | --- |
| 原始搜索响应、抓取正文 | Foundation | 云端不保存 |
| 每日生成内容 | Foundation 生成，云端保存发布副本 | 两端均可读取，职责不同 |
| 每日运行与 API 调用记录 | Foundation | 云端只保留必要的发布状态 |
| 待上传队列 | Foundation | 云端无需感知 |
| 划词、备注、关注模式、暂停状态 | Front-line | Foundation 保存执行副本 |
| 关注执行结果 | Foundation 生成，Front-line 关联展示 | 两端按同一任务 ID 对齐 |
| 用户账号与登录状态 | Front-line | Foundation 不保存 |

### 5.2 技术栈定位与原则

> 核心技术路线已确认：**Foundation 与 Front-line 均使用 Go + React/TypeScript/Vite，前端构建产物由 Go 后端托管；本系统自有 API 只使用 GET 与 POST。**  
> 辅助库仍属于实施选型，目前尚未安装依赖、生成锁文件或修改项目清单；具体版本在实施时按兼容性锁定。

选型原则：

- **两端统一服务端工具链**：都使用 Go、Chi、`pgx/v5` 和结构化日志，减少跨项目上下文切换。
- **两端统一前端工具链**：都使用 React、TypeScript、Vite、React Router、TanStack Query、Tailwind CSS、Radix UI 和 Lucide。
- **单服务交付**：两个项目都在 Docker 构建阶段生成前端，再由 Go `embed` 内嵌；运行容器不启动 Node.js。
- **关系数据与 JSON 并存**：PostgreSQL 保存业务关系，JSONB 保存提供方原始响应和可演进载荷。
- **明确的 HTTP 方法边界**：GET 只读，POST 执行创建与命令；通过路径和 `action` 表达操作，不使用其他 HTTP 方法。
- **不增加非必要中间件**：首版不使用 Redis、消息队列、向量数据库或独立任务调度服务。

### 5.3 技术栈总览

| 层次 | Foundation / NAS | Front-line / 云服务器 |
| --- | --- | --- |
| 服务端语言 | Go，沿用 `go.mod` 的 Go 1.25.5 | Go；默认与 Foundation 统一工具链，初始化项目时创建自己的 `go.mod` |
| Web 框架 | `net/http` + Chi Router | `net/http` + Chi Router |
| 前端 | React + TypeScript + Vite SPA | React + TypeScript + Vite SPA |
| 前端路由 | React Router | React Router |
| 服务端状态 | TanStack Query | TanStack Query |
| 包管理 | Go Modules；前端使用 pnpm | Go Modules；前端使用 pnpm |
| API | HTTP/JSON，Go Handler，仅 GET/POST | HTTP/JSON，Go Handler，仅 GET/POST |
| 数据库 | PostgreSQL 独立实例 | PostgreSQL，部署形态按云服务器现状决定 |
| 数据访问 | `pgx/v5` + 显式参数化 SQL | `pgx/v5` + `sqlc` |
| 数据库迁移 | `golang-migrate/migrate` | `golang-migrate/migrate` |
| 定时任务 | `robfig/cron/v3` + PostgreSQL 锁 | 不承担每日新闻调度，只处理关注任务与状态 |
| 配置 | 环境变量 + Go 结构体解析与校验 | 环境变量 + Go 结构体解析与校验 |
| 参数校验 | Go 结构体校验 + JSON Schema | Go 结构体校验 + JSON Schema |
| 日志 | Go `log/slog` | Go `log/slog` |
| UI 基础 | Tailwind CSS + Radix UI + Lucide | Tailwind CSS + Radix UI + Lucide |
| Markdown | `react-markdown` + `remark-gfm` + `rehype-sanitize` | `react-markdown` + `remark-gfm` + `rehype-sanitize` |
| 测试 | Go `testing`、Testcontainers、Vitest、Playwright | Go `testing`、Testcontainers、Vitest、Playwright |
| 构建与部署 | Vite 构建前端，Go `embed` 内嵌，Docker 多阶段构建 | Vite 构建前端，Go `embed` 内嵌，Docker 多阶段构建 |

PostgreSQL 默认采用 16 或兼容的更高稳定版本；如果现有实例版本不同，实施时先核对兼容性，不强制替换用户已有数据库。

### 5.4 Foundation 服务端技术细节

| 组件 | 默认方案 | 选择理由 |
| --- | --- | --- |
| HTTP 服务 | Go `net/http` + Chi | 标准库为基础，路由轻量，中间件生态清晰 |
| 数据库连接 | `pgx/v5` | PostgreSQL 支持成熟，连接池与上下文控制明确 |
| SQL 访问 | `pgx/v5` 显式参数化 SQL | 直接控制事务、锁和 SQL，便于审计；首版不引入 sqlc 代码生成 |
| 数据迁移 | `golang-migrate/migrate` | 顺序 SQL 迁移文件，适合发布流程执行 |
| 定时调度 | `robfig/cron/v3` | 支持可配置 cron 表达式，与应用单容器部署匹配 |
| 并发保护 | PostgreSQL advisory lock | 防止重启或重复触发导致同一每日任务并发执行 |
| 配置解析 | 环境变量 + Go 结构体 | 与现有 `.env.example` 方向一致，不在镜像中写入秘密 |
| HTTP 客户端 | Go `net/http` 封装 Provider 接口 | 统一 Tavily、DeepSeek 的超时、重试、用量和错误分类 |
| UUID | `github.com/google/uuid` | 用于 `run_id`、`generation_id` 等标识 |
| 日志 | `log/slog` JSON Handler | 标准库结构化日志，无需额外日志服务 |

Provider 接口至少隔离以下能力：

```text
Search(query, budget) → 统一候选结果
Fetch(url)           → 统一正文结果
Usage()              → 可用时返回额度信息
```

业务流水线只依赖内部接口，不直接依赖 Tavily 或 DeepSeek 的响应结构。

### 5.5 两端 React 前端与 Go 托管

- **React + TypeScript + Vite**：两端均构建 SPA，复用相同的组件开发方式。
- **React Router**：Foundation 管理控制台与 Front-line 阅读器分别定义自己的页面路由。
- **TanStack Query**：处理 GET 查询、POST 命令、缓存失效和失败反馈，不引入大型全局状态库。
- **Tailwind CSS + CSS 变量设计令牌**：分别实现两套原型的视觉风格，不强求页面外观一致。
- **Radix UI + Lucide**：用于对话框、菜单、单选操作和图标，保留可访问性基础。
- **React Markdown + 消毒插件**：渲染 AI 内容，不信任模型输出或外部网页内容。
- **Go `embed`**：Vite 的 `dist/` 构建产物嵌入 Go 二进制，由后端提供静态资源和前端路由回退。

Foundation 开发环境可分别启动 Go API 与 Vite 开发服务器；Front-line 同理。生产环境两端都只运行 Go 服务。

### 5.6 Front-line 服务端技术细节

| 组件 | 默认方案 | 选择理由 |
| --- | --- | --- |
| HTTP 服务 | Go `net/http` + Chi | 与 Foundation 统一，同一服务托管前端和 API |
| 数据库连接与 SQL | `pgx/v5` + `sqlc` | SQL 与事务显式，类型安全，便于契约测试 |
| 数据迁移 | `golang-migrate/migrate` | 与 Foundation 使用相同迁移工具 |
| API 校验 | Go 结构体校验 + JSON Schema | 对浏览器请求、NAS 载荷和环境变量统一校验 |
| 登录 | 单用户密码 + Argon2id + 数据库不透明会话令牌 | 不引入 OAuth，支持会话撤销 |
| 密码哈希 | `golang.org/x/crypto/argon2` | 使用 Go 维护的密码学库和成熟算法 |
| 会话 Cookie | `HttpOnly`、`Secure`、合适 `SameSite` | 浏览器只持有随机会话令牌，数据库保存其哈希与过期时间 |
| 划词 | 浏览器 Selection / Range API + 纯文本锚点 | 满足精确划词，不引入重型富文本编辑器 |
| 日志 | `log/slog` JSON Handler | 与 Foundation 统一字段和 `request_id` 约定 |
| 前端构建 | React/Vite/pnpm，仅在 Docker 构建阶段使用 Node.js | 运行镜像不包含 Node.js 或前端包依赖 |

实施时需要复核 Go、`x/crypto` 与目标 Docker 架构的兼容性；无论锁定的版本如何，“不明文保存密码、不使用永久 JWT 代替可撤销会话”都是约束。

### 5.7 数据、契约与时间处理

- **API 风格**：HTTP/JSON，仅 GET/POST；内部接口版本前缀为 `/api/internal/v1`。
- **GET 语义**：只读且无业务副作用；需要物化任务或改变状态的拉取操作必须使用 POST。
- **POST 语义**：创建资源或执行命令；通过请求体 ID、`action` 和幂等键表达具体操作。
- **契约文档**：使用 OpenAPI 3.1 描述全部接口；只声明 GET/POST，并保留 JSON Schema 校验。
- **跨语言类型**：Go 服务端负责权威校验，TypeScript 负责前端类型和表单提示，通过契约测试确保一致。
- **关系数据**：新闻包、版本、分类、事件、来源、关注和执行记录使用普通关系表。
- **JSONB**：保存原始提供方响应、可扩展元数据和错误上下文，不把核心查询字段全部塞进 JSONB。
- **时间字段**：数据库使用 `TIMESTAMPTZ`；API 使用 RFC 3339 时间字符串。
- **新闻包日期**：使用 `YYYY-MM-DD`，与明确配置的业务时区结合解释。
- **前端日期显示**：使用 `Intl.DateTimeFormat` 并显式传入时区，不依赖浏览器本地时区的隐式行为。
- **Markdown**：仅作为展示正文，唯一 ID、状态、来源关系和关注锚点仍使用结构化字段。

### 5.8 测试与质量工具

| 范围 | 默认工具 |
| --- | --- |
| Go 单元测试 | 标准库 `testing`，优先表驱动测试 |
| Go 静态检查 | `gofmt`、`go vet`、`golangci-lint` |
| PostgreSQL 集成测试 | Testcontainers for Go；无法启动 Docker 的环境使用明确的集成测试配置 |
| TypeScript 单元/组件测试 | Vitest + React Testing Library |
| 浏览器端到端测试 | Playwright |
| TypeScript 静态检查 | `tsc --noEmit` + ESLint |
| 格式统一 | Prettier、Go `gofmt` |
| API 契约 | OpenAPI 3.1 + 固定 JSON 测试夹具 + 两端契约测试 |
| HTTP 方法约束 | 路由测试覆盖所有端点，非允许方法返回 `405`；GET 副作用测试 |
| 依赖与秘密检查 | 依赖漏洞扫描、锁文件审查、Git 秘密扫描；不把密钥写入测试夹具 |

真实 DeepSeek/Tavily 调用不参与默认单元测试，使用保存的响应夹具；真实 API 仅在受控冒烟测试中以小预算执行。

### 5.9 Docker 与开发运行方式

**两端共同的构建流程：**

1. Node.js 构建阶段使用 pnpm 安装前端依赖并执行 Vite 构建。
2. Go 构建阶段编译服务，并通过 `embed` 纳入前端 `dist/` 产物。
3. 运行阶段使用精简 Linux 镜像、CA 证书、时区数据和非 root 用户。
4. 最终容器只启动 Go 进程，不安装或启动 Node.js。
5. Go 静态文件服务处理前端资源；非 API 的 GET 前端路由回退到 `index.html`，API 路由不能回退到 SPA。
6. 静态资源使用内容哈希与缓存策略，`index.html` 不设置长期不可变缓存。

**Foundation 部署差异：**

- Compose 只管理 Foundation 应用；PostgreSQL 按现有配置作为独立实例。
- 日志目录和需要持久化的文件通过卷挂载。

**Front-line 部署差异：**

- 云服务器默认使用 Caddy 作为 HTTPS 反向代理；若已有 Nginx/Caddy，则复用现状。
- 数据库优先复用已有 PostgreSQL；没有可用实例时，再由 Compose 增加 PostgreSQL 服务与持久卷。
- 通过容器健康检查、`restart: unless-stopped` 和数据库备份保证基本可运维性。

**开发环境：**

- Go 1.25.5 或两端统一确认的兼容版本。
- Node.js Active LTS 与 pnpm，仅用于前端开发和构建。
- Docker / Docker Compose。
- 可访问的 PostgreSQL 测试实例。
- 版本通过两端 Go Modules、`package.json`、pnpm lockfile 与 Docker 基础镜像标签明确锁定。

### 5.10 技术栈选型结论

- 两个项目最终都是一个 Go 服务，生产容器均不运行 Node.js。
- React 与 TypeScript 贯穿两端，但保留各自独立的页面设计和业务状态。
- 前端构建产物由 Go `embed` 托管，减少静态文件服务、跨域配置和部署单元。
- PostgreSQL 同时支撑事务、JSONB、版本和关注状态，无需额外数据中间件。
- 自有 API 只使用 GET/POST，GET 无副作用，POST 通过显式命令和幂等键保证行为可预测。
- 当前 HTML 文件只是设计原型；实施时按上述技术栈重建组件，不把原型脚本直接当作生产代码。

## 6. 每日新闻生产流程

### 6.1 流程步骤

1. **确定新闻包日期与运行 ID**
   - 每次运行生成唯一 `run_id`。
   - 每次内容生成生成唯一 `generation_id`。
   - 新闻包所属日期在任务开始时固定，避免跨午夜后写入错误日期。

2. **拉取关注任务**
   - 拉取尚未完成的一次性关注。
   - 拉取当前日期需要执行的持续关注。
   - 本次拉取完成后才创建的划词进入下一次任务。

3. **生成搜索计划**
   - 普通分类根据分类配置、当前日期和近期事件生成有限数量的查询。
   - 关注任务结合划词原文、上下文、用户备注和历史结果生成查询。
   - 查询数、结果数和正文抓取数均有预算上限。

4. **执行搜索**
   - 按 Tavily 优先、DeepSeek 降级的策略执行。
   - 保存原始响应和提供方信息。
   - 不同提供方结果统一转换为内部候选结构。

5. **候选筛选**
   - 先根据标题、摘要、来源、时间和相关性筛选。
   - 避免对所有搜索结果直接抓取正文，控制成本与耗时。

6. **正文抓取与清洗**
   - 只抓取入选候选。
   - 保留标题、URL、站点、发布时间、正文、抓取时间和内容哈希。
   - 无正文时可以保留摘要，但必须标记证据不足，不能伪装成完整正文。

7. **去重与事件归并**
   - 第一层：规范化 URL 与内容哈希去重。
   - 第二层：结合近期标题和事件记录，由 AI 辅助判断是否属于同一事件。
   - 同一事件的多个来源可合并，重要后续进展可关联旧事件。

8. **AI 生成**
   - 分类简报：用于快速了解当天主线。
   - 事件摘要：用于列表浏览。
   - 详细整理：背景、当前进展、关键事实、仍需确认的信息。
   - 关注结果：回应原划词和用户备注，而不是泛化成普通新闻。

9. **引用校验**
   - 每个事件至少有一个真实来源。
   - 引用 ID 必须能在本次或历史已核验来源中找到。
   - URL 不得由模型自行编造。
   - 发布时间未知时保持为空，不做推测。

10. **本地保存**
    - 保存生成内容、来源关系、版本信息和上传队列。
    - 后续阶段失败时复用已有成果，不重复执行已成功的付费步骤。

11. **上传与发布**
    - 先上传云端草稿，再发布指定版本。
    - 成功发布后再确认关注任务完成。

### 6.2 失败隔离

- 每个分类独立执行和保存。
- AI 分类失败不应阻断 ACG 分类。
- 某个关注任务失败不应阻断其他关注任务。
- 允许发布部分完成的新闻包，但必须明确展示失败或缺失状态。
- 不使用旧新闻冒充当天成功生成的内容。

## 7. 搜索服务与降级策略

### 7.1 服务职责

| 服务 | 用途 |
| --- | --- |
| Tavily Search | 优先执行网页搜索 |
| Tavily Extract | 优先抓取入选页面正文 |
| Tavily Usage | 查询实际用量与限额 |
| DeepSeek Search API | Tavily 不可用或额度耗尽后的结构化搜索 |
| DeepSeek Fetch API | 降级路径中的正文抓取 |
| DeepSeek 模型 API | 搜索计划辅助、筛选、事件归并、简报与详细整理 |

DeepSeek 对话式 `deepseek_web_search` 服务端工具曾经评估，但本项目已确认采用独立 Search/Fetch API，以便统一处理结构化结果、去重、引用与预算。

### 7.2 路由与异常处理

| 情况 | 处理方式 |
| --- | --- |
| 未配置 Tavily Key | 直接使用 DeepSeek |
| Tavily 用量达到实际限额 | 本轮剩余任务切换 DeepSeek，并记录原因 |
| Tavily 返回普通限流 `429` | 优先按 `Retry-After` 做有限重试，不直接视为月度额度耗尽 |
| Tavily 网络错误、超时或 `5xx` | 有界重试；仍失败可降级，并标记本轮为降级运行 |
| Tavily Key 无效 | 记录配置异常，本轮可降级，等待用户修正配置 |
| 请求参数错误 `400` | 修正或记录错误，不盲目换提供方重复请求 |
| DeepSeek 余额不足或持续失败 | 当前任务明确失败或部分完成，不无限循环降级 |
| DeepSeek 模型生成失败 | 复用已保存的搜索与正文，只重试生成阶段 |

### 7.3 额度管理

- 使用 Tavily 官方 Usage API 返回的实际 `usage` 和 `limit`，不把当前免费额度硬编码为永久常量。
- 按批次查询用量，并结合本地调用记录估算剩余预算，避免为每次搜索额外调用一次 Usage API。
- 用量恢复以接口实际返回为准，不自行假定月度重置日期。
- 搜索、正文抓取和模型 Token 分别记录。
- 普通新闻和关注任务分别预留预算，避免持续主题过多后挤占普通新闻。
- 达到预算后应显示部分完成或未执行原因，不能静默忽略任务。

官方说明：

- [DeepSeek 网页搜索](https://api-docs.deepseek.com/zh-cn/guides/search/)
- [DeepSeek 网页抓取](https://api-docs.deepseek.com/zh-cn/guides/fetch/)
- [DeepSeek 对话式联网工具](https://api-docs.deepseek.com/zh-cn/guides/web_tools/)（已评估，但不是本方案选定的降级路径）
- [Tavily Usage API](https://docs.tavily.com/documentation/api-reference/endpoint/usage)
- [Tavily Credits & Pricing](https://docs.tavily.com/documentation/api-credits)

价格、额度和限流规则以实施时的官方文档与接口返回为准。

## 8. 内容模型

### 8.1 内容层级

```text
Edition 每日新闻包
└── EditionVersion 发布版本
    ├── Section：AI
    │   └── Item：事件 1、事件 2……
    ├── Section：ACG
    │   └── Item：事件……
    └── Section：关注追踪
        └── Item：关注结果……
            └── Source：来源 1、来源 2……
```

### 8.2 Edition / EditionVersion

| 字段 | 说明 |
| --- | --- |
| `edition_date` | 新闻包所属日期，按配置时区计算 |
| `generation_id` | 一次生成任务的 UUID |
| `schema_version` | 上传结构版本 |
| `status` | 草稿、部分完成、已发布、失败 |
| `created_at` / `published_at` | 创建与发布时间 |

规则：

- 已发布版本不原地修改。
- 补跑产生新的 `generation_id` 与新版本。
- 云端保留当前发布版本指针。
- 划词绑定原版本，后续补跑不会破坏旧划词。

### 8.3 Section

| 字段 | 说明 |
| --- | --- |
| `kind` | `ai`、`acg`、`follow_up` |
| `brief_markdown` | 分类简报 |
| `status` | 成功、失败、部分完成 |
| `error_summary` | 可展示错误摘要，不包含密钥或内部敏感信息 |

### 8.4 Item

| 字段 | 说明 |
| --- | --- |
| `client_item_key` | Foundation 生成的稳定唯一键，用于幂等上传 |
| `title` | 事件标题 |
| `summary` | 列表短摘要 |
| `detail_markdown` | AI 详细整理 |
| `published_at` | 来源事件发布时间，可为空 |
| `event_key` | 跨天事件归并与去重 |
| `follow_run_id` | 关注结果关联任务，普通新闻为空 |
| `sort_order` / `importance` | 展示顺序与重要程度 |

### 8.5 Source

云端保存：

- 来源标题。
- 规范化 URL。
- 站点名称。
- 发布时间。
- 搜索或抓取提供方。
- 与事件的引用关系。

Foundation 额外保存：

- 原始搜索响应。
- 抓取正文。
- 内容哈希。
- 抓取时间。
- 清洗与解析状态。

## 9. 关注功能模型

### 9.1 FollowUp：用户意图

| 字段 | 说明 |
| --- | --- |
| `document_version_id` | 原新闻包版本 |
| `item_id` | 原新闻事件 |
| `selected_text` | 完整划词原文 |
| `prefix` / `suffix` | 前后文，用于辅助定位 |
| `start_offset` / `end_offset` | 相对于纯文本正文的偏移 |
| `note` | 用户补充的问题或关注重点 |
| `mode` | `once` 或 `continuous` |
| `status` | 一次性：待处理、已完成、已取消；持续性：活跃、暂停、已取消 |
| `created_at` / `last_checked_at` | 创建与最近检查时间 |

划词定位不依赖容易变化的 HTML DOM，而是使用“文档版本 + 事件 + 纯文本偏移 + 原文 + 前后文”。

### 9.2 FollowUpRun：一次执行

| 字段 | 说明 |
| --- | --- |
| `follow_up_id` | 所属关注主题 |
| `target_edition_date` | 目标新闻包日期 |
| `status` | `pending`、`completed`、`no_update`、`failed` |
| `result_item_key` | 对应的新闻事件 |
| `attempt_number` | 第几次执行，从 1 开始；每次重试创建新记录并递增 |
| `last_error` | 最近错误摘要 |
| `started_at` / `completed_at` | 执行时间 |

### 9.3 一次性与持续关注

**一次性关注：**

主题状态与单次执行状态分别定义：

```text
FollowUp（主题）：
pending → completed
pending → cancelled

FollowUpRun（单次执行）：
pending → completed
        → no_update
        → failed
```

- 执行结果为 `completed` 或 `no_update` 时，一次性主题标记为 `completed` 并归档，不再自动创建后续任务。
- 执行结果为 `failed` 时，失败记录保留，但主题仍为 `pending`，可在重试策略允许时创建新的执行记录。
- 主题取消后不再创建新任务，已有执行历史保留。

**持续关注：**

```text
active ↔ paused
active → cancelled
```

持续主题本身保持活跃，每天创建独立 `FollowUpRun`：

- 有实质新进展：生成结果事件并进入当日关注追踪。
- 无实质新进展：记录 `no_update` 和检查时间，不重复发布旧内容。
- 暂停后不再生成新任务，历史结果保留。
- 恢复后继续从下一次每日任务开始检查。

## 10. 云端内部 API 契约

所有 NAS 与云端之间的接口统一位于：

```text
/api/internal/v1
```

### 10.0 全局 HTTP 方法约束

本系统所有自有 API **只允许 GET 与 POST**：

- **GET 严格只读**：不得创建任务、修改状态、增加阅读进度或物化关注执行记录。
- **POST 承载命令**：创建、上传、发布、关注拉取、结果确认、重试和状态变更都使用 POST。
- **不使用其他 HTTP 方法**：方法不匹配时返回 `405 Method Not Allowed`，并给出允许的方法。
- **POST 必须考虑幂等**：上传与发布使用稳定 ID；创建关注可使用客户端请求 ID；暂停、恢复、取消等重复命令应产生相同最终状态。
- **拉取使用 POST 的原因**：`follow-runs/pull` 可能物化持续关注的当日执行记录，因此不能设计成有副作用的 GET。
- **不使用方法覆盖隧道**：不通过 `_method`、方法覆盖请求头等方式模拟其他动词。

路径采用“查询资源 + 命令端点”风格，而不是依赖 HTTP 动词表达全部语义。

### 10.1 上传每日草稿版本

```http
POST /api/internal/v1/editions/upload
```

语义：

- `edition_date` 与 `generation_id` 均从 JSON 请求体读取。
- 创建或重复提交同一个草稿版本。
- 相同 `generationId` 和相同内容：幂等成功。
- 相同 `generationId` 但内容不同：返回 `409 Conflict`，防止异常覆盖。
- 不同 `generationId`：创建新的草稿版本。
- 上传成功不等于已发布。

请求结构示意：

```json
{
  "schema_version": 1,
  "generation_id": "01JEXAMPLEGENERATIONID",
  "edition_date": "2026-12-26",
  "sections": [
    {
      "kind": "ai",
      "status": "ready",
      "brief_markdown": "今日分类简报……",
      "items": [
        {
          "client_item_key": "item_example_001",
          "title": "示例事件标题",
          "summary": "示例摘要",
          "detail_markdown": "示例详细整理……",
          "published_at": null,
          "event_key": "event_example_001",
          "follow_run_id": null,
          "sources": [
            {
              "source_key": "source_001",
              "title": "示例来源",
              "url": "https://example.com/article",
              "site_name": "Example",
              "published_at": null,
              "provider": "tavily"
            }
          ]
        }
      ]
    }
  ]
}
```

以上 JSON 只说明字段结构，不代表真实新闻或正式数据。

### 10.2 发布指定版本

```http
POST /api/internal/v1/editions/publish
```

请求体：

```json
{
  "edition_date": "2026-12-26",
  "generation_id": "01JEXAMPLEGENERATIONID"
}
```

语义：

- 原子切换当前发布版本。
- 重复发布同一版本无副作用。
- 允许发布部分完成的版本，但各分类状态必须明确。
- 已被划词引用的旧版本继续保留。

### 10.3 拉取关注任务

```http
POST /api/internal/v1/follow-runs/pull
```

请求包含：

- `edition_date`。
- `limit`。
- 必要的调用方身份与请求 ID。

返回：

- 尚未完成且状态为 `pending` 的一次性执行记录。
- 当日需要执行的持续关注记录。
- `follow_run_id`、原划词、上下文、备注和历史结果摘要。

语义：

- 云端可为活跃持续主题物化当日执行记录。
- 拉取不会直接把任务标记为完成。
- 采用至少一次投递：NAS 拉取后崩溃且尚未确认时，下次返回同一个 `pending` 执行记录和相同 `follow_run_id`。
- 已经标记为 `failed` 的记录不原样重取。一次性主题仍允许重试时，下一次拉取创建新的执行记录、生成新的 `follow_run_id`，并递增 `attempt_number`；旧失败记录继续保留。
- 持续主题某次失败后保留历史，下一每日任务为新日期创建新执行记录，不自动补写过去的失败日期；手动补跑属于单独操作。
- 手动重试只使失败的一次性主题重新具备后续拉取资格，不会在浏览器请求中直接调用 NAS。
- 通过稳定任务 ID、结果键和幂等上传消除重复。

### 10.4 确认关注执行结果

```http
POST /api/internal/v1/follow-runs/ack
```

确认类型：

- `completed`：存在已发布的结果事件。
- `no_update`：已执行搜索，但没有可靠的新进展。
- `failed`：执行失败，返回可展示的错误摘要。

规则：

- 只有新闻版本保存并发布成功后才发送成功确认。
- 上传成功但确认失败时，只重试确认，不重新搜索。
- 云端在标记 `completed` 前应验证结果事件确实存在。

### 10.5 通用错误约定

| HTTP 状态 | 用途 |
| --- | --- |
| `400` | 请求结构或字段错误 |
| `401` / `403` | 鉴权失败或权限不足 |
| `404` | 新闻包、版本或任务不存在 |
| `405` | 使用了 GET/POST 以外的方法，或当前端点不支持该方法 |
| `409` | 幂等键冲突或版本状态冲突 |
| `422` | 内容校验失败，例如引用不存在 |
| `429` | 请求过快 |
| `5xx` | 服务端错误，可按策略重试 |

错误响应应包含稳定的错误码、可展示摘要和 `request_id`，不返回密钥、数据库连接串或内部堆栈。

## 11. 云端浏览器 API

浏览器 API 与 NAS 内部 API 分离，浏览器不能调用上传、发布和关注拉取接口。

首版建议接口：

| 方法与路径 | 用途 |
| --- | --- |
| `GET /api/editions` | 日期与历史新闻包列表 |
| `GET /api/editions/{date}` | 当前发布版本详情 |
| `POST /api/follow-ups` | 创建划词、备注和关注模式 |
| `GET /api/follow-ups` | 关注管理列表 |
| `GET /api/follow-ups/{id}` | 关注详情与执行历史 |
| `POST /api/follow-ups/update` | 通过 `action` 修改备注、暂停、恢复或取消 |
| `POST /api/follow-ups/retry` | 允许失败的一次性关注在下一次拉取时创建新执行记录 |

`POST /api/follow-ups/update` 请求体使用显式动作：

```json
{
  "follow_up_id": "follow_example_001",
  "action": "pause"
}
```

支持的 `action` 为 `update_note`、`pause`、`resume`、`cancel`。`update_note` 同时携带 `note`，其他动作不依赖当前页面状态。

`POST /api/follow-ups/retry` 请求体只携带 `follow_up_id`。取消和暂停通过状态命令完成，不提供物理删除接口。

`POST /api/follow-ups` 创建关注时携带 `client_request_id`，服务端按用户和该 ID 去重，防止双击或网络重试创建两条关注。重复暂停、恢复、取消或重试命令必须收敛到同一状态，不得创建额外执行记录。

具体路径命名可在实现时微调，但只允许 GET/POST、GET 无副作用、POST 命令幂等的约束不变。

## 12. 任务状态与一致性

### 12.1 Foundation 每日运行

```text
pending → running → succeeded
                  → partial
                  → failed
```

当前阶段单独记录：

```text
拉取关注
→ 搜索计划
→ 搜索
→ 候选筛选
→ 正文抓取
→ 去重与事件归并
→ AI 生成
→ 引用校验
→ 本地保存
→ 上传草稿
→ 发布
→ 关注确认
```

### 12.2 本地上传队列

采用 outbox 思路：

1. 生成内容与待上传记录在同一个本地事务中保存。
2. 上传器读取待发送记录。
3. 云端草稿保存、发布和关注确认分别更新同步状态。
4. 云端不可用时只重试同步，不重新搜索或调用模型。
5. 进程在“上传中”状态退出后，启动时可将其恢复为待重试。

### 12.3 幂等键

| 场景 | 幂等依据 |
| --- | --- |
| 每日草稿上传 | `edition_date + generation_id` |
| 新闻事件 | `client_item_key` |
| 关注结果 | `follow_run_id + client_item_key` |
| 发布 | `generation_id` |
| 关注确认 | `follow_run_id + generation_id + result_status` |

## 13. 定时、漏跑与故障恢复

- 时区统一配置，当前已有配置示例使用 `Asia/Shanghai`。
- 具体每日运行时间尚未确认，必须可配置。
- 同一时刻只允许一个每日主任务执行，可使用数据库锁防止并发。
- 启动时检查是否存在需要补跑的新闻包。
- 补跑保留原计划所属日期，不因为实际执行时间跨日而改变新闻包日期。
- 搜索窗口主要以上次成功运行时间为依据，并设置最大回看时长。
- 最大回看时长是配置项，不在本方案中锁定具体小时数。
- 搜索和正文抓取成果保存后，生成失败只重试生成。
- 云端断网时保留本地成果，恢复后从上传队列继续。
- 部分分类失败时，其他分类仍可发布，页面必须显示真实状态。

## 14. 前端设计方案

两套高保真原型均为独立 HTML 文件，不包含后端逻辑，也不代表已经开始应用编码。

### 14.1 Foundation：本地情报生产控制台

设计方向：深色导航、浅色工作区、清晰的运行状态与额度信息。

覆盖页面：

- 今日概览。
- 生产流程与云端同步状态。
- Tavily / DeepSeek 路由与额度。
- 每日任务与运行日志。
- AI / ACG 分类配置。
- 关注任务队列。
- 来源归档。

文件：

- [Foundation 高保真 HTML 原型](../design/foundation-console.html)
- [Foundation 首屏 PNG 预览](../design/foundation-console-preview.png)

![Foundation 控制台首屏预览](../design/foundation-console-preview.png)

### 14.2 Front-line：云端每日阅读器

设计方向：暖白背景、杂志式排版、长文阅读与低干扰关注操作。

覆盖页面：

- 每日简报与最近日期。
- AI、ACG、关注追踪分类。
- 文章详细整理与来源引用。
- 划词后的一次性/持续关注选择。
- 用户备注。
- 关注管理、暂停与恢复。
- 历史新闻归档。

文件：

- [Front-line 高保真 HTML 原型](../../front-line/design/frontline-reader.html)
- [Front-line 文章与关注状态 PNG 预览](../../front-line/design/frontline-reader-preview.png)

![Front-line 文章阅读与划词关注预览](../../front-line/design/frontline-reader-preview.png)

该 PNG 展示文章与划词关注状态，不是每日首页。

### 14.3 原型检查情况

- 已在内置浏览器以 1280×720 检查 Foundation 首屏与 Front-line 文章页。
- 已检查各页面导航、关键交互、横向溢出和控制台错误。
- 已实际操作关注方式切换、备注填写、保存反馈、暂停/恢复与归档导航。
- 其他页面通过结构与交互检查，但未逐页进行完整视觉截图审查。
- 原型中的新闻、日期、额度、费用和运行数据全部为设计示例，不是真实生产数据。

## 15. 安全方案

### 15.1 传输与内部接口

- 云端全站使用 HTTPS。
- NAS 与云端之间使用独立、高熵的服务端令牌。
- 令牌不放在 URL、前端页面或日志中。
- 上传接口限制请求大小并校验结构。
- 浏览器会话与内部服务端凭证完全分离。

### 15.2 用户登录

- 首版单用户也需要登录。
- 登录 Cookie 设置 `HttpOnly`、`Secure` 和合适的 `SameSite`。
- 使用 Cookie 的写操作需要考虑 CSRF 防护。
- 默认同源部署，不开放不必要的跨域访问。

### 15.3 内容安全

- AI 生成的 Markdown 在渲染前过滤危险 HTML 和非 HTTP(S) 链接。
- 云端不执行新闻正文中的脚本或页面指令。
- 搜索结果、网页正文和模型输出都视为不可信输入。
- 来源 URL 必须来自实际采集结果，不能由模型补造。
- 日志不记录 API Key、令牌、Cookie 或数据库密码。

## 16. 部署方案

### 16.1 Foundation / NAS

- 应用以 Docker 容器运行。
- 根据当前 `.env.example`，PostgreSQL 是独立实例，不属于应用 Compose 管理范围。
- 应用只通过连接信息访问数据库，不负责数据库安装、数据目录和生命周期。
- 日志和需要的本地文件通过持久卷保存。
- 定时调度在应用内部运行，首版不额外引入任务队列服务。
- 不需要向公网开放 NAS 入站端口。
- 必须能访问 DeepSeek、Tavily 和云端 Front-line 的 HTTPS 地址。

### 16.2 Front-line / 云服务器

- 部署 Web 应用与云端数据库。
- 通过 HTTPS 反向代理对外提供服务。
- 内部 API 与浏览器 API 使用不同鉴权方式。
- 数据库备份、云服务器规格、现有数据库与反向代理现状在实施前核对。
- 服务端采用 Go + Chi；前端采用 React/TypeScript/Vite，构建产物通过 Go `embed` 内嵌并由后端托管。
- 云端数据库默认采用 PostgreSQL，但复用现有实例还是随 Compose 部署，仍需根据云服务器现状确认。

### 16.3 备份边界

Foundation 备份重点：

- 原始材料与正文。
- 生成内容与版本。
- 运行记录和上传队列。
- 数据库备份。

Front-line 备份重点：

- 发布版本。
- 划词与关注主题。
- 执行记录和结果关联。
- 用户账号数据。

## 17. 配置建议

以下为实现阶段的配置建议，不表示所有名称已经最终固定。

### 17.1 Foundation

| 配置 | 说明 |
| --- | --- |
| `TZ` | 容器与任务时区 |
| `APP_PORT` | 本地应用端口 |
| `DB_HOST` / `DB_PORT` / `DB_NAME` / `DB_USER` / `DB_PASSWORD` | 独立 PostgreSQL 连接 |
| `DEEPSEEK_API_KEY` | 仅首次启动时初始化数据库；之后在「服务配置」页面维护 |
| `DEEPSEEK_BASE_URL` / `DEEPSEEK_MODEL` | 接口地址与生成模型名称，由环境变量提供，修改后需重启 |
| `TAVILY_API_KEY` | 可选；仅首次启动时初始化数据库；之后在「服务配置」页面维护 |
| `TAVILY_BASE_URL` | Tavily 接口地址，由环境变量提供 |
| `CLOUD_BASE_URL` / `CLOUD_INTERNAL_TOKEN` | 仅首次启动时初始化数据库；之后在「服务配置」页面维护；两项都配置后启用云同步 |
| `NEWS_SCHEDULE` | 每日运行计划 |
| `NEWS_LOOKBACK_HOURS` | 最大回看范围 |
| 分类查询、结果、正文抓取预算 | 控制成本与运行时间 |
| 关注任务独立预算 | 防止持续主题挤占普通新闻 |

Foundation 的 DeepSeek Key、Tavily Key、Cloud Base URL 和 Cloud Internal Token 可在控制台「服务配置」页面维护，并保存在本地 PostgreSQL 的 `integration_settings` 表。按当前仅部署在本地 NAS、基本不暴露公网的边界，这四个字段以明文保存，不做应用层加密；访问控制依赖 NAS 与数据库本身的访问边界。

首次启动时环境变量仅作为初始值写入数据库一次，之后以页面保存的数据库值为准。`GET /api/integrations` 只返回是否已配置和掩码，不回传原文；保存后运行时搜索路由、DeepSeek 客户端和云端客户端立即更新，无需重启。配置云端前仅保存在本地的旧版本不会自动补传，新的运行或手动补跑才进入同步队列。

### 17.2 Front-line

| 配置 | 说明 |
| --- | --- |
| PostgreSQL 连接 | 优先复用现有实例；没有可用实例时再由 Compose 部署 |
| 用户密码哈希或认证配置 | 不保存明文密码 |
| 会话令牌散列与过期策略 | Cookie 只保存随机不透明令牌，数据库保存其哈希并设置过期时间 |
| `FOUNDATION_INTERNAL_TOKEN` | 验证 NAS 内部请求 |
| 公共基础 URL | 生成正确的站点与回调地址 |

真实密钥只能进入本地环境配置、本地 PostgreSQL 的 `integration_settings` 表或秘密管理机制，不写入方案文档、HTML 原型或版本库。

## 18. 可观测性

每次每日运行至少记录：

- `run_id`、`generation_id` 和新闻包日期。
- 当前阶段、开始时间、结束时间和最终状态。
- 每个提供方的搜索、抓取、成功、失败与重试次数。
- Tavily 额度检查与降级原因。
- 每个分类的事件数、来源数和失败摘要。
- 云端上传、发布和关注确认状态。
- `follow_run_id`，用于串联关注拉取、执行、上传和确认。
- 云端 `request_id`，用于跨项目排查。

日志应可定位问题，但不能泄露认证信息或完整敏感配置。

## 19. 测试策略

### 19.1 单元测试

- URL 规范化与内容哈希。
- 提供方结果统一转换。
- 错误分类与降级决策。
- 新闻包日期和补跑日期计算。
- 划词纯文本偏移与前后文定位。
- 状态机非法转换拒绝。

### 19.2 契约测试

- 使用保存的 Tavily / DeepSeek 示例响应作为测试夹具。
- 云端草稿上传、重复上传和冲突响应。
- 发布重复调用无副作用。
- 关注拉取至少一次投递。
- 重复确认不会生成重复结果。
- 无效引用返回内容校验错误。

### 19.3 集成与端到端测试

- 从本地搜索夹具到生成新闻包。
- 从新闻包上传到云端阅读。
- 从云端划词到 NAS 拉取，再回到关注结果。
- 云端不可用后的本地留档与恢复上传。
- 任务中断后的阶段恢复。

### 19.4 真实 API 冒烟测试

- 在单元和契约测试通过后进行。
- 使用极小查询与抓取预算。
- 明确记录真实调用次数，避免测试无意义消耗额度。

## 20. MVP 实施顺序

### 阶段 0：实施前确认

- 按第 5 节技术栈锁定两端 Go 生态依赖、React 依赖和 Node.js 前端构建工具的具体版本。
- 核对云服务器数据库、HTTPS、认证和备份现状。
- 确定每日运行时间、分类条数、搜索预算和保留策略。

### 阶段 1：数据表与接口契约

- 建立两端核心表结构。
- 固定上传、发布、关注拉取和确认协议。
- 建立 `run_id`、`generation_id`、`client_item_key` 等标识。

### 阶段 2：搜索适配层

- 实现 Tavily 与 DeepSeek 客户端。
- 实现统一结构、用量记录、错误分类和降级。
- 完成提供方契约测试。

### 阶段 3：每日新闻流水线

- 实现 AI 与 ACG 分类生产。
- 实现正文留存、去重、生成、引用校验和本地版本保存。
- 实现定时执行、阶段重试和漏跑补执行。

### 阶段 4：云端接收与阅读

- 实现草稿上传、版本发布和幂等处理。
- 实现登录、每日阅读、分类与来源展示。
- 按 Front-line 原型实现主要页面。

### 阶段 5：划词关注闭环

- 实现划词锚点、备注和关注模式。
- 实现任务拉取、一次性和持续关注执行。
- 实现关注管理、暂停、恢复、取消和结果关联。

### 阶段 6：Docker 与可靠性收尾

- 完善部署配置、健康检查、备份说明和日志。
- 验证断网、重启、漏跑、重复上传和部分失败。
- 执行受控的真实 API 冒烟测试。

## 21. 验收标准

至少通过以下场景，才认为首版闭环完成：

1. Tavily 可用时优先使用，达到实际限额后切换 DeepSeek。
2. 普通 `429` 按限流处理，不误判为月度额度耗尽。
3. AI 与 ACG 均能生成简报、详细整理和真实来源链接。
4. 原始正文保留在 NAS，云端不展示网页全文。
5. 同一新闻包重复上传不会产生重复事件。
6. 同一 `generation_id` 携带不同内容会返回冲突。
7. 云端断网期间成果仍保留在 NAS，恢复后无需重新搜索即可上传。
8. 一次性关注只成功完成一次，重复拉取不会造成重复结果。
9. 持续关注每天检查，暂停后停止，恢复后继续。
10. 持续关注无新进展时记录检查状态，不重复发布旧内容。
11. 文档补跑产生新版本，旧划词仍能定位到原版本。
12. 某分类失败会被明确展示，不拿旧内容冒充新内容。
13. 无效引用、伪造 URL 和危险 Markdown 不能进入已发布页面。
14. 云端内部接口不能被浏览器用户或未授权请求调用。
15. 日志和页面中不出现 API Key、令牌、Cookie 或数据库密码。
16. 所有自有 API 只允许 GET/POST，其他方法返回 `405`；重复 GET 不产生任务、状态或阅读进度变化。
17. 两端生产容器只运行 Go；React 子路由可直接访问，未知 API 不错误回退到 `index.html`。

## 22. 实施前待确认项

以下事项不影响整体架构成立，但会影响具体实现，需要在对应阶段开始前确认：

| 待确认项 | 影响 |
| --- | --- |
| 辅助库与构建工具的具体版本 | 核心路线已确认；实施时选择相互兼容的稳定版本，并通过锁文件固定 |
| 云服务器现有数据库与反向代理 | 部署拓扑和迁移方式 |
| 每日运行时间 | 定时配置与关注截止点 |
| AI / ACG 详细关键词和来源偏好 | 查询计划与内容质量 |
| 每分类条数、查询数和正文抓取预算 | 成本、耗时和覆盖率 |
| 原始正文与历史运行记录保留时长 | NAS 存储和清理任务 |
| 云端与 NAS 备份方式 | 故障恢复能力 |
| 是否需要手机端专项高保真稿 | 后续设计工作量；当前原型未把移动端作为专项交付 |

## 23. 当前交付物与状态

| 交付物 | 状态 |
| --- | --- |
| 整体需求与职责边界 | 已确认 |
| 搜索与 AI 处理方案 | 已完成设计 |
| 数据模型、接口和状态机 | 已完成设计 |
| Foundation 高保真前端原型 | 已完成 |
| Front-line 高保真前端原型 | 已完成 |
| 技术栈与选型理由 | 核心路线已确认并写入第 5 节，辅助库尚未安装或锁定版本 |
| 整体方案文档 | 本文档 |
| Foundation 应用代码 | 首版已完成（Go + React/Vite，pgx/v5 显式 SQL；DeepSeek / Tavily / 云端凭据支持页面配置并持久化到数据库） |
| Front-line 应用代码 | 尚未开始 |
| Docker 实际部署 | Foundation 已提供 Dockerfile 与 Compose，当前环境无 Docker，尚未实际构建镜像；真实 DeepSeek / Tavily / Front-line 联调待配置密钥后执行 |
| 真实 API 联调 | 尚未开始 |

## 24. 总结

本方案的核心是：

- **Foundation 负责可信生产**：搜索、正文、AI、引用、留档和调度都集中在本地。
- **Front-line 负责阅读与意图收集**：云端不持有搜索密钥，只保存发布内容和用户关注。
- **搜索与写作解耦**：Tavily 和 DeepSeek 可以降级切换，但后续流程保持统一。
- **内容版本化与同步幂等**：补跑、重试和断网恢复不会制造重复数据。
- **关注任务可管理**：一次性和持续关注都有明确生命周期，无更新时不制造重复新闻。
- **技术栈保持轻量且统一**：两端均使用 Go + React/Vite，前端由 Go 托管，接口只使用 GET/POST，并采用 PostgreSQL 与 Docker。
- **先完成可靠闭环，再扩展能力**：首版避免引入不必要的基础设施和外围功能。
