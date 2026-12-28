# AGENTS.md

Foundation：部署在本地 NAS 的个人新闻生产端（Go 后端内嵌 React 控制台），负责搜索、正文抓取、AI 整理、本地归档、定时调度与向云端 Front-line 同步。整体设计见 `docs/news-system-solution.md`。

## Setup commands

- Install deps: `go mod download`；前端 `cd web && pnpm install --frozen-lockfile`
- Start dev:    `go run ./cmd/foundation`（`http://127.0.0.1:16893`）；前端热更新另开终端 `cd web && pnpm dev`（Vite 把 `/api` 代理到 `127.0.0.1:16893`）
- Build:        `cd web && pnpm build` → `CGO_ENABLED=0 go build -trimpath -ldflags="-s -w" -o bin/foundation ./cmd/foundation`
- Test:         `go test ./...`
- Lint:         `gofmt -l cmd internal migrations web`（输出必须为空）与 `go vet ./...`
- Typecheck:    `cd web && pnpm typecheck`

前端产物需先构建：`web/embed.go` 用 `//go:embed all:dist` 内嵌 `web/dist`，而 `web/dist` 不入库；`go:embed` 要求模式至少匹配一个文件，缺失时 Go 包无法编译，`go run ./...` 与 `go test ./...` 都会受影响。

## Project layout

- `cmd/foundation/` — 应用入口
- `internal/ai/` — 基于 `callable` 的模型客户端与提示词（模型对话走 `callable.Client.Create`；DeepSeek 独立 Search/Fetch 仍在 `internal/provider/`）
- `internal/cloud/` — Front-line 内部 API 客户端
- `internal/config/` — 环境变量与配置校验（`.env` 由 godotenv 加载）
- `internal/httpapi/` — 管理 API、中间件与静态资源托管
- `internal/logging/` — 控制台与按日期分目录日志
- `internal/model/` — 领域模型
- `internal/pipeline/` — 每日生产流水线、证据、引用与版本保存
- `internal/provider/` — Tavily / DeepSeek Search-Fetch 与降级路由
- `internal/service/` — 运行工作器、outbox worker、调度器
- `internal/store/` — PostgreSQL 存储实现
- `internal/textclean/` — 入库前的 UTF-8 / NUL 清洗
- `migrations/` — 数据库迁移（`//go:embed *.sql`，golang-migrate）
- `web/` — React/Vite 控制台（pnpm，构建产物嵌入 Go）
- `docs/`、`design/` — 方案文档与早期 HTML 原型

## Code style

- Go：gofmt 标准格式；代码注释用英文（文档与提交信息用中文）；错误用 `fmt.Errorf("...: %w", err)` 包装；日志用 `log/slog`。
- 前端：TypeScript `strict`；单引号、无分号、2 空格缩进，类型导入用 `import type`；UI 文案为中文；Tailwind 工具类配合 `tailwind.config.js` 中的主题色。
- 仓库内没有 ESLint / Prettier / golangci-lint 配置；CI 的静态检查只有 gofmt、`go vet` 与 `tsc --noEmit`。
- 迁移以成对文件组织（`migrations/0000NN_*.up.sql` + `.down.sql`），新增迁移沿用这一形式。

## Testing instructions

- 单元测试（不需要数据库）：`go test -race -count=1 ./...`
- 集成测试（需要 PostgreSQL 与 `DB_*` 环境变量）：`FOUNDATION_DB_TESTS=1 go test -race -p 1 -count=1 -v ./internal/httpapi ./internal/pipeline ./internal/store`
  - 测试会创建并自动清理 `foundation_it_*` 临时 schema；`-p 1` 必须保留，否则不同包会争抢数据库级 advisory lock。
  - PowerShell：`$env:FOUNDATION_DB_TESTS='1'; go test -race -p 1 -v ./internal/httpapi ./internal/pipeline ./internal/store`
- 前端：`cd web && pnpm test`（Vitest + jsdom，配置在 `web/vite.config.ts`）
- 新增行为补测试；同包内已有 `*_test.go`、`*_integration_test.go`、`*.test.ts` 可作参考。
- CI：`.github/workflows/ci.yml`（推送 `master`、PR、手动触发）依次跑 web build + test → gofmt / `go vet` / race 单元测试 / PostgreSQL 集成测试（出现 `--- SKIP:` 即判失败）/ 二进制构建 → Docker 镜像构建。

## PR & commit conventions

- 默认分支 `master`；从它切分支，不直接推送。
- 现有提交使用 Conventional Commits 前缀（`feat:`、`ci:`），描述为中文；沿用这一风格。
- 改动涉及管理 API、云同步契约或环境变量时，同步更新 `README.md` 的对应章节。
- CI 全绿后开 PR（`gh pr create`）。

## Security

- 不提交密钥：`.env` 已被 `.gitignore` 忽略，`.env.example` 是模板；日志不输出 API Key、令牌或数据库密码。
- `GET /api/integrations` 只返回是否已配置与掩码，不回传原文；改动前先看 `internal/httpapi/token_safety_integration_test.go`。
- 管理 API 只用 `GET` / `POST`；`POST` 强制 `application/json`，并校验 `Origin` / `Sec-Fetch-Site` / `Host` 白名单——放宽这些校验会重新打开 CSRF 与 DNS Rebinding。
- 外部搜索、网页与模型输出都按不可信数据处理：入库前清 NUL 并保证 UTF-8 合法，引用编号走白名单，AI 生成的 Markdown 经 `rehype-sanitize`。
- 控制台没有登录，只面向受信任的本地网络，不要直接暴露到公网。
- `*.sh` 必须保持 LF（`.gitattributes`）。
