# Foundation

[![CI](https://github.com/great-magician-01/foundation/actions/workflows/ci.yml/badge.svg)](https://github.com/great-magician-01/foundation/actions/workflows/ci.yml)

Foundation 是部署在本地 NAS 的个人新闻生产端，负责搜索、正文抓取、AI 整理、本地归档、定时调度和向云端 Front-line 同步。整体设计见 [docs/news-system-solution.md](docs/news-system-solution.md)。

## 已实现能力

- 每日定时任务与手动运行/补跑，支持漏跑补执行和中断后阶段续跑。
- Tavily 优先搜索与正文提取；额度耗尽或有限重试失败后切换 DeepSeek 独立 Search/Fetch API；单个页面在 Tavily 抓取 404 无正文时也支持按 URL 降级 DeepSeek Fetch。
- **AI 工具循环检索（路线 A）**：普通分类由 DeepSeek 通过标准 Function Calling 多轮调用后端提供的 `search_web`、`fetch_page` 工具自主检索、换语言/域名补漏并试读重点页面；工具底层仍走统一搜索路由与预算限制，工具循环异常或未发起检索时该分类自动退回本地多语言模板查询。
- **搜索参数与时间窗结构化**：不再依赖把完整日期写进查询字符串。后端传递精确回看窗口（供应商预过滤日期向两侧各放宽 1 天，本地再做精确窗口过滤），Tavily 固定请求 `include_published_date: true`、支持按场景选择 `news`/`general` topic、语言加权与域名 `prefer`/`restrict`；DeepSeek Search 由后端安全拼接 `after:`/`before:`/`site:` 与 `ori_question`。
- **日期解析与上限保护**：支持 RFC3339、Tavily 官方 RFC1123 格式以及业务时区下的无时区时间；无发布时间的候选保留参与召回但排序降权。单次结果数对 Tavily 自动钳制到 ≤20、DeepSeek 钳制到 ≤50，避免调大参数触发 400/422 且不降级的问题。
- **跨供应商 RRF 与事件聚类**：候选按查询内名次计算 RRF 贡献并叠加多查询命中，URL 冲突时累加 RRF、累加命中数并保留最高分而非首见锁死；抓取前做锚点感知的标题事件聚类与域名软配额，把抓取预算分给更多独立事件而非同一新闻的多篇转载。
- **两阶段事件整理**：第一阶段基于全量聚类后的候选卡片（含标题/摘要/发布时间，硬上限最高 90 张，不再只看前 20 条证据）结合分类说明、关注方向与近期已报道事件做事件归并和跨天去重；第二阶段按小批次（4 条一组）生成详情，截断或解析失败自动二分批次并对漏项做一轮成对补漏，引用与 URL 经白名单校验。
- **召回漏斗与发现事件池**：运行详情页展示「原始返回 → 去重候选 → 正文/摘要 → 发现独立事件 → 发布条目」漏斗与每个分类的检索方式；第一阶段发现的全部独立事件列表可在本地查看，同时保持云端 `EditionPayload` v1 契约不变。
- URL 规范化与去重、原始响应/正文留存、引用校验与安全过滤。
- AI、ACG 两个内置分类，可在控制台调整关注方向、检索语言、优先/排除域名、检索模式、启用状态和各项预算。
- 云端 outbox：上传草稿 → 发布版本 → 确认关注结果，按阶段重试。
- 基于 PostgreSQL 的版本化新闻包、来源归档、关注任务和运行日志。
- Go 后端内嵌 React 控制台，只使用 GET/POST API。
- 云端 Front-line 是独立项目，不在本仓库内；它需要按 `docs/news-system-solution.md` 与下列同步契约实现。

## 技术栈

- 后端：Go 1.25.5、Chi、`pgx/v5`、`golang-migrate`、`robfig/cron/v3`、`log/slog` + [`logwriter`](https://github.com/great-magician-01/logwriter)；模型调用使用 [`callable`](https://github.com/great-magician-01/callable)（OpenAI 兼容 Chat Completions 接口）。
- 前端：React、TypeScript、Vite、React Router、TanStack Query、Tailwind CSS、Radix Dialog、Lucide、React Markdown + `rehype-sanitize`。
- 数据库：外部 PostgreSQL（应用自动创建 `DB_SCHEMA` 并执行迁移；不管理数据库生命周期）。
- 部署：Docker 多阶段构建，前端构建产物通过 Go `embed` 托管。

## 本地启动

1. 准备 PostgreSQL，并在项目根目录根据 `.env.example` 配置 `.env`。
2. 构建前端（需要 Node.js 22+ 与 pnpm 10）：

   ```bash
   cd web
   pnpm install
   pnpm build
   cd ..
   ```

3. 启动服务：

   ```bash
   go run ./cmd/foundation
   ```

   打开 <http://127.0.0.1:16893>。本地开发前端时可另开终端运行 `cd web && pnpm dev`，Vite 会将 `/api` 代理到 `127.0.0.1:16893`。

> DeepSeek / Tavily / Front-line 凭据可在控制台「服务配置」页面填写并保存到数据库。未配置搜索与模型服务时服务仍可启动，但每日任务会在搜索阶段明确失败，不会生成假新闻。

## Docker 部署（NAS）

```bash
docker compose up -d --build
docker compose logs -f foundation
```

- 容器内固定监听 `16893`，宿主机端口由 `.env` 的 `APP_PORT` 决定。
- PostgreSQL 是独立实例，不在 Compose 中；`DB_HOST` 必须填写容器可访问的主机名或 IP（不要填容器内的 `127.0.0.1`）。
- `./data` 挂载到 `/app/data`，保存按日期分目录的日志与上传目录。
- 容器入口脚本 `docker-entrypoint.sh` 先以 root 将 `/app/data` 属主修正为 `10001:10001`，再通过 `gosu` 降权到非 root 用户 `app`（uid 10001）运行主程序。因此在 Linux NAS 上全新创建或已由其他管理员账号创建的 `./data` 都能直接启动，无需手动 `chown`（挂载后宿主 `./data` 内文件属主会变为 uid 10001）。
- `.env` 不进入镜像（`.dockerignore`），部署时由 `env_file` 注入。
- 健康检查使用 `GET /api/ready`。

## 环境变量

| 变量 | 说明 |
| --- | --- |
| `TZ` | 时区，默认 `Asia/Shanghai` |
| `APP_PORT` | 宿主机端口；应用监听端口，默认 `16893` |
| `APP_ALLOWED_HOSTS` | 可选额外 Host 白名单（逗号分隔，支持域名或 IP）。默认允许 `localhost`、回环/私网/链路本地 IP 及 `.local`/`.lan`/`.internal`/`.home.arpa` 后缀；反向代理自定义域名访问时需在此显式加入 |
| `LOG_DIR` / `UPLOAD_DIR` | 本地日志与上传目录 |
| `LOG_LEVEL` | `debug` / `info` / `warn` / `error` |
| `DB_HOST` / `DB_PORT` / `DB_NAME` / `DB_USER` / `DB_PASSWORD` | PostgreSQL 连接，必填（密码可空） |
| `DB_SCHEMA` / `DB_SSLMODE` | 数据库 schema（自动创建）/ SSL 模式 |
| `DEEPSEEK_API_KEY` | 仅首次启动时作为初始值写入数据库；之后在「服务配置」页面修改 |
| `DEEPSEEK_BASE_URL` / `DEEPSEEK_MODEL` | 默认 `https://api.deepseek.com` / `deepseek-chat` |
| `TAVILY_API_KEY` | 可选；仅首次启动初始化，之后在「服务配置」页面配置并保存到数据库 |
| `TAVILY_BASE_URL` | 默认 `https://api.tavily.com` |
| `CLOUD_BASE_URL` / `CLOUD_INTERNAL_TOKEN` | 仅首次启动初始化；之后在「服务配置」页面配置，两项都配置后启用同步 |
| `NEWS_SCHEDULE` | 每日 5 段 cron（分钟、小时为固定值，如 `0 7 * * *`），默认 `0 7 * * *`；拒绝 `@every`、子日级步进和 `TZ=`/`CRON_TZ=` 覆盖 |
| `NEWS_LOOKBACK_HOURS` | 搜索回看小时数（实际过滤超出时间窗的候选并用于规划提示词），默认 `72` |
| `NEWS_FOLLOW_PULL_LIMIT` | 单次关注拉取上限，默认 `50` |
| `NEWS_RUN_TIMEOUT` | 单次运行超时，默认 `25m` |
| `NEWS_CATCHUP_MAX_DAYS` | 启动/周期检查补跑窗口天数，默认 `2`；`0` 关闭自动补跑 |
| `PROVIDER_TIMEOUT` / `MODEL_TIMEOUT` | 搜索/抓取与模型请求超时，默认 `90s` / `180s` |
| `OUTBOX_POLL_INTERVAL` / `SCHEDULER_POLL_INTERVAL` | 后台轮询间隔，默认 `5s` / `20s` |

`NEWS_SCHEDULE`、`NEWS_LOOKBACK_HOURS`、`NEWS_FOLLOW_PULL_LIMIT` 在首次启动时写入数据库 `settings`，此后以控制台修改后的数据库值为准。

## 服务配置（页面）

打开控制台「服务配置」（`/settings`）可填写 DeepSeek API Key、Tavily API Key、Front-line 云端地址与内部令牌。

- 配置保存在 PostgreSQL 的 `integration_settings` 表（单行记录）。按当前本地 NAS 部署约定，以明文存储，不做应用层加密；请限制 NAS 与数据库的访问范围。
- 为防止旧令牌被发往错误地址：单独修改 `cloud_base_url` 而没有同时填写新的内部令牌时，会清空已保存的内部令牌（`cloud.configured` 变为 `false`），重新填写令牌后恢复同步。
- 首次启动时，`.env` 中的 `DEEPSEEK_API_KEY`、`TAVILY_API_KEY`、`CLOUD_BASE_URL`、`CLOUD_INTERNAL_TOKEN` 仅用于初始化数据库记录一次；此后以数据库中的页面配置为准，再次修改 `.env` 不会覆盖已保存的值。
- `GET /api/integrations` 只返回是否已配置与掩码（例如 `••••abcd`），不会回传密钥或令牌原文。输入框留空表示保持当前值；勾选清除选项后再保存才会移除。
- 保存后立即更新内存中的搜索路由、DeepSeek 客户端和云端客户端，无需重启。outbox 工作器始终运行，配置云端后会在下一次轮询继续处理待发送消息。
- 配置云端前生成并仅保存在本地的旧版本不会自动补传；保存配置后的新运行或手动补跑才会进入同步队列。
- `DEEPSEEK_BASE_URL`、`DEEPSEEK_MODEL`、`TAVILY_BASE_URL` 仍由环境变量提供，修改后需要重启服务。

## 分类检索与召回配置

普通分类（`ai`、`acg`）在数据库 `categories` 表中保存检索策略，控制台「新闻分类 → 编辑」可视化修改（或直接调用 `POST /api/categories/update`）：

| 字段 | 说明与默认值 |
| --- | --- |
| `focus_areas` | 关注方向（1-20 个）。迁移 `000004` 在旧默认 5 项完全未改动时升级为 8 项更细粒度方向；已自定义的方向不被覆盖 |
| `languages` | 目标检索语言代码列表（如 `zh`、`en`、`ja`）。AI 默认 `["zh","en"]`，ACG 默认 `["ja","zh","en"]`。提示模型用对应语言检索一手来源，Tavily 同时做语言加权（不做严格语言硬过滤以免误杀双语页） |
| `preferred_domains` | 优先官方/一手域名（最多 50 个，纯域名）。作为候选 RRF 加权及给 AI 的定向参考域名；AI 工具参数中默认 `prefer` 模式，不会把全网结果硬排除 |
| `exclude_domains` | 排除的低质/聚合域名（最多 50 个）。同时传给 Tavily `exclude_domains` 并在本地入库前做域名后缀匹配过滤，对 DeepSeek 降级结果同样生效 |
| `search_topic` | `mixed`（默认，AI 可按快讯选 `news`、官方/作品选 `general`，兜底查询交替使用）、`news`（强制 news）、`general`（强制 general）。Tavily `news` 偏主流媒体快讯且自带发布时间，`country` 等参数仅在 general 可用，因此不一刀切 |
| `max_queries` | 每个普通分类的 `search_web` 搜索次数硬预算（1-20，默认由 5 提升至 10；本地兜底模板查询数也受其约束）。划词关注任务不使用该工具循环预算 |
| `max_results_per_query` | 单次查询结果数（1-50，默认由 10 提升至 15）。Tavily 官方单次上限 20，后端自动按 20 请求；DeepSeek 上限 50 |
| `max_items` | 最终简报发布的入选事件上限（1-50，默认 12）。第一阶段仍会对最多约 90 张候选卡片做全量归并筛选，超出 `max_items` 的其他已发现独立事件在运行详情「发现事件池」中可见；输出 Token 与分批详情会随配置自动扩展 |
| `max_fetches` | 正文抓取预算（0-100，默认由 20 提升至 30）。工具循环中试读的页面会计入该预算并复用已抓正文，剩余额度按事件簇与域名多样性分配 |

数据库迁移 `000004_search_recall` 还会新增 `run_candidates.rrf_score`/`hit_count` 和按 scope 记录检索进度与统计的 `run_search_scopes` 表（用于工具循环检索的中断续跑与漏斗展示）。启动时自动执行迁移；请使用重新编译后的二进制运行，避免旧二进制在不兼容 schema 上运行。

## 调度与恢复

- 使用 cron 调度，时区固定为 `TZ`；定时表达式要求每天最多一次（5 段且分钟/小时为固定值），数据库已安装 cron 后仍会在周期检查中自愈对齐 DB 最新设置；若数据库中遗留了不兼容的旧 cron 表达式，启动/周期检查会自动回退并落库为安全的 `0 7 * * *` 而不会导致启动失败；同一时刻只允许一个每日任务执行（进程内串行 + PostgreSQL advisory lock + 全局 active 唯一索引）。
- 运行状态：`pending → running → succeeded / partial / failed`；每个阶段写入 `run_stages` 与 `run_logs`。
- 进程重启后，`pending/running` 的任务会从尚未完成的阶段继续；已保存的查询、候选、正文、分类结果不会重复请求。
- 运行启动时通过 Tavily `/usage` 检查额度；额度耗尽后本轮剩余查询自动切到 DeepSeek。普通 `429` 先有限重试，`400` 参数错误不降级（单次 `max_results` 已按供应商上限钳制，避免参数超限），`5xx`/网络错误重试后降级。Tavily Extract 对单个 URL 返回 404 无正文时会尝试 DeepSeek Fetch，但不会因此全局禁用 Tavily。
- 数据库层全局同时只允许一个 active（`pending/running`）运行；并发手动运行或补跑冲突返回 `409`。
- 进程重启后，`pending/running` 的任务从尚未完成的阶段继续；普通分类工具循环按 scope 记录完成状态与统计，已完成 scope 不重复调用模型/搜索，单个已完成查询哈希也会跳过；未完成的查询、未抓取的候选与失败的分区生成会单独重试。
- 手动重跑从未持久化过版本行的失败任务（`RequeueFailedRun`）时，除重置 running 阶段外，还会重置残留的 `fetch` 完成态、旧异常遗留的 `save=completed` 状态、含失败查询的 `search` 完成态以及零候选的检索 scope 记录，避免补跑跳过正文抓取或漏搜失败查询；已成功的单条查询和已抓正文仍被复用。
- 手动重跑一个**尚未保存任何版本**的 `failed` 运行（如超时或数据库瞬断）会复用原 `run_id` 与 `generation_id` 重新入队，直接复用已保存的搜索/正文和已完成分区；已保存版本的日期重跑则生成新的 `generation_id`。
- 只有 `succeeded`/`partial` 的结果会落版本并入队云端上传；整体 `failed`（无有效条目）的运行只记录本地失败状态，不覆盖本地或云端已有版本。版本按同一 `edition_date` 的单调 `version_no` 防回退，退避后晚到的旧版本 publish 会被跳过（标记 `skipped`），不会把当前发布指针改回旧版本。
- 版本写入、`CompleteStage(save)`、run 终态与 upload outbox 入队在同一个数据库事务内提交。outbox 严格按 upload 成功→入队 publish→publish 成功→入队 follow_ack 的链条推进；云端不可用时只重试同步消息，不重新搜索或调用模型。
- outbox 的 `sending` 消息有租约超时恢复，批内回写失败或取消会立即退回待发送（短延迟后重试），状态回写带认领状态与 `attempts` 守卫。若 upload/publish 永久失败，未确认的关注任务 `ack_status` 会收敛为 `failed` 供界面重试。
- 云端按至少一次契约重投同一 `follow_run_id` 时，若本地已生成过结果则复用该结果并关联到当前运行一并上传/发布后再确认，不重复付费搜索；同一日期后续重跑生成的新版本也会结转该日期已完成的关注结果，且不再对已 `acked` 的任务重复发送确认。
- 搜索与抓取遵循 `lookback_hours` 回看窗口（窗口终点为 `min(now, 目标日期次日 00:00)`、起点为终点减去 `lookback_hours`；供应商侧日期预过滤向两侧各放宽 1 天避免边界误杀，本地对有发布时间候选按精确时间过滤；无发布时间候选保留但在 RRF 排序中降权），默认 `72` 小时。规划与整理提示词中直接给出该窗口的精确 RFC3339 起止时间。
- 服务启动时和周期检查中，会按 `NEWS_CATCHUP_MAX_DAYS` 补执行最近窗口内缺失的日期；已有失败记录的日期不会自动重复补跑，避免反复消耗额度。

## 云端内部同步契约

所有请求为 `POST`，使用 `Authorization: Bearer <CLOUD_INTERNAL_TOKEN>` 和 `X-Request-Id`。

| 阶段 | 路径 | 请求体 |
| --- | --- | --- |
| 拉取关注 | `/api/internal/v1/follow-runs/pull` | `{"edition_date":"YYYY-MM-DD","limit":50}` |
| 上传草稿 | `/api/internal/v1/editions/upload` | `EditionPayload`（`schema_version`、`generation_id`、`edition_date`、`sections`） |
| 发布版本 | `/api/internal/v1/editions/publish` | `{"edition_date":"YYYY-MM-DD","generation_id":"..."}` |
| 确认关注结果 | `/api/internal/v1/follow-runs/ack` | `{"follow_run_id":"...","generation_id":"...","edition_date":"YYYY-MM-DD","status":"completed|no_update|failed","result_item_key":"...","error_summary":"..."}` |

拉取响应支持 `{"runs":[...]}`（同时兼容 `{"items":[...]}`）。每个关注任务包含 `follow_run_id`、`follow_up_id`、`mode`（`once`/`continuous`）、`selected_text`、`prefix`、`suffix`、`note`、`source_edition_date`、`source_item_title`、`history`、`attempt_number`、`target_edition_date`。

上传载荷中的每个 `item` 包含 `client_item_key`、`title`、`summary`、`detail_markdown`、`published_at`、`event_key`、`follow_run_id`、`sources`；每个来源包含 `source_key`、`title`、`url`、`site_name`、`published_at`、`provider`。Front-line 应按版本幂等保存，在 `generation_id` 相同而内容不同返回 `409`，发布成功后才确认关注结果。

## 管理 API

自有 API 只使用 `GET` / `POST`，其他方法返回 `405`（含 `HEAD`）；`GET` 严格只读。所有 `POST` 必须携带 `Content-Type: application/json`（否则返回 `415`）。带 `Origin` 或 `Sec-Fetch-Site` 的跨站请求会被拒绝（`403`），请求 `Host` 也受默认私网/本机白名单及 `APP_ALLOWED_HOSTS` 约束，以防局域网内浏览器跨站请求（CSRF）和 DNS Rebinding。

| 方法 | 路径 | 用途 |
| --- | --- | --- |
| GET | `/api/health` | 存活检查 |
| GET | `/api/ready` | 数据库就绪检查 |
| GET | `/api/dashboard` | 今日概览、统计、服务状态、分类、最近运行及今日运行 `today_run` |
| GET | `/api/integrations` | 服务配置视图（仅返回是否配置与掩码） |
| POST | `/api/integrations/update` | 更新 DeepSeek / Tavily / 云端同步配置并立即生效 |
| GET | `/api/categories` | 分类配置 |
| POST | `/api/categories/update` | 更新 AI/ACG 分类配置（支持 `preferred_domains`、`exclude_domains`、`languages`、`search_topic`；未传的新字段保留原值） |
| GET | `/api/settings` | 调度设置 |
| POST | `/api/settings/update` | 修改 cron、回看小时数或关注拉取上限 |
| GET | `/api/runs` | 运行记录 |
| POST | `/api/runs/start` | 创建手动运行（可选 `edition_date`；若该日期存在未保存版本的 `failed` 运行则优先复用原运行续跑） |
| GET | `/api/runs/{id}` | 运行阶段、日志、章节内容、同步消息与全量同步统计 `sync_summary` |
| GET | `/api/follow-ups` | 本地关注任务队列 |
| GET | `/api/sources` | 本地来源归档（支持 `q` 搜索） |
| GET | `/api/sources/{id}` | 本地来源详情与正文 |
| GET | `/api/sync` | outbox 统计与最近消息 |
| POST | `/api/sync/retry` | 重置失败同步消息并重新排队 |

## 项目结构

```text
cmd/foundation/        应用入口
internal/ai/           基于 callable 的模型客户端与提示词（DeepSeek 模型调用）
internal/cloud/        Front-line 内部 API 客户端
internal/config/       环境变量与配置校验
internal/httpapi/      管理 API、中间件与静态资源托管
internal/logging/      控制台与按日期目录日志
internal/model/        领域模型
internal/pipeline/     每日生产流水线、证据、引用与版本保存
internal/provider/     Tavily / DeepSeek Search/Fetch 与降级路由
internal/service/      运行工作器、outbox worker、调度器
internal/store/        PostgreSQL存储实现
migrations/            数据库迁移（embed）
web/                   React/Vite 控制台（构建产物嵌入 Go）
docs/                  整体方案文档
design/                早期 HTML 设计原型
```

## 测试与检查

```bash
# Go 单元测试（不需要数据库；若本机未先构建前端，需先执行下方的 pnpm build 以生成 web/dist）
go test ./...

# 隔离 schema 的 PostgreSQL 集成测试（会创建并自动清理 foundation_it_* 临时 schema）
# 使用 -p 1 串行执行包，避免不同包同时运行时争抢数据库级运行锁
FOUNDATION_DB_TESTS=1 go test -race -p 1 -v ./internal/httpapi ./internal/pipeline ./internal/store

# 前端类型检查、单元测试与构建
cd web
pnpm build
pnpm test
```

Windows PowerShell 中设置环境变量：

```powershell
$env:FOUNDATION_DB_TESTS='1'; go test -race -p 1 -v ./internal/httpapi ./internal/pipeline ./internal/store
```

### CI（GitHub Actions）

`.github/workflows/ci.yml` 在推送到 `master`、发起 Pull Request 或手动触发（`workflow_dispatch`）时运行：

- **Web**：安装锁定依赖，`pnpm build`（含 `tsc --noEmit`）与 `pnpm test`，并上传 `web/dist` 供 Go 任务嵌入。
- **Go**：`gofmt` 检查、`go vet ./...`、无数据库单元测试（`-race`）、PostgreSQL 16 集成测试（串行 `-p 1`，断言无测试被 `SKIP`）与 Linux 二进制构建。
- **Docker**：使用 Buildx 完整构建生产镜像（不推送），验证多阶段构建与 `Dockerfile` 可用性。

## 安全说明

- `.env` 不进入镜像或版本库；日志不输出 API Key、令牌或数据库密码。
- 页面中的 AI 生成 Markdown 使用 `rehype-sanitize` 过滤，来源正文以纯文本展示。
- 外部搜索/网页/模型输出都视为不可信数据：入库前统一清除 NUL 字节并保证 UTF-8 合法，正文引用编号经过白名单过滤，Markdown 中不属于已采集证据的伪造/钓鱼 http(s) 链接也会被移除；仅摘要证据会明确标记证据不足。
- 当前 Foundation 控制台面向受信任的本地网络，未内置登录；请勿直接暴露到公网。`POST` 接口已强制 `application/json` 并校验 `Origin`/`Sec-Fetch-Site`/`Host` 白名单以拦截浏览器跨站 CSRF 与常见 DNS Rebinding；自定义反向代理域名需配置 `APP_ALLOWED_HOSTS`。
