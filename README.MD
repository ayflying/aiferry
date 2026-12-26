<div align="center">

<img src="docs/assets/aiferry-logo.png" alt="AiFerry Logo" width="96" height="96" />

# AiFerry（AI 摆渡）

**面向团队与多项目并行的多渠道 AI 模型聚合网关与运维控制台**

基于 GoFrame v2 与 Vue 3 构建，将分散的上游模型渠道、多账号密钥、协议差异与精细计费收束为一条稳定、可观测、可止损的统一入口。

![Go](https://img.shields.io/badge/Go-GoFrame_v2-00ADD8?style=flat-square&logo=go&logoColor=white)
![Vue](https://img.shields.io/badge/Frontend-Vue_3_%2B_Element_Plus-42B883?style=flat-square&logo=vue.js&logoColor=white)
![Docker](https://img.shields.io/badge/Docker-ayflying%2Faiferry-2496ED?style=flat-square&logo=docker&logoColor=white)
![License](https://img.shields.io/badge/License-MIT-00B884?style=flat-square)

</div>

---

## 界面预览

> 下方演示动图使用 **100% 合成脱敏数据**录制，完整展示公开主页、仪表盘、渠道管理、模型与价格、访问密钥与用量日志六大核心界面。

<div align="center">
  <img src="docs/assets/aiferry-preview.gif" alt="AiFerry 界面预览（已脱敏）" width="100%" />
</div>

---

## 核心能力

### 1. 统一兼容端点与四向协议互通

业务端只需配置一次 `Base URL` 与 `sk-...` 访问密钥，支持普通 JSON 与 SSE 流式响应：

- **文本与推理**：`GET /v1/models`、`POST /v1/chat/completions`、`POST /v1/responses`
- **向量与重排**：`POST /v1/embeddings`、`POST /v1/rerank`（见 [Rerank 重排中转](docs/rerank-api.md)）
- **图像与音视频**：`POST /v1/images/generations`、`POST /v1/images/edits`、`POST /v1/audio/speech`、`POST /v1/audio/transcriptions`、`POST /v1/videos` / `/v1/video/generations`（见 [视频生成适配层设计](docs/video-adapter.md)）
- **账单与额度查询**：`GET /v1/dashboard/billing/subscription`、`GET /v1/dashboard/billing/usage`、`GET /v1/dashboard/billing/channels`（见 [账单查询 API](docs/billing-api.md)）
- **四向自动协议转换**：支持 `chat_to_responses`、`responses_to_chat`、`chat_to_anthropic`、`responses_to_anthropic` 自动转换与全局/渠道两级开关，完整还原并行工具调用、多模态与思考流（见 [协议自动转换](docs/protocol-conversion.md)）
- **thinking 透传与正文污染守卫**：原样透传思考字段不改写历史；自动拦截上游把内部协议标签写进正文的坏响应并交回候选重试（见 [思考字段与正文污染守卫](docs/reasoning-echo.md)）

### 2. 24 种内置渠道类型与组合级容错调度

内置 24 种常见官方、聚合与订阅型渠道模板（支持自定义扩展）：

| 类别 | 内置渠道类型 |
| --- | --- |
| 官方大模型 | OpenAI、Anthropic、Google Gemini、AWS Bedrock、DeepSeek、智谱 API、火山方舟 Ark、MiniMax、小米 MiMo、Ollama |
| 聚合与中转 | OpenRouter、硅基流动、七牛云 AI、NewAPI、Sub2API |
| 编码与专项套餐 | 官方 Codex 套餐、智谱 Coding Plan、火山方舟 Coding Plan / Agent Plan / 视频、WorkBuddy、OpenCode Go / Zen、Command Code |

- **精细路由与故障转移**：按优先级、权重与「渠道 × 模型 × 密钥」组合健康分调度；支持备用上游地址、最多三渠道故障转移、Redis 冷却与瞬时 5xx 退避重试（仅对尚未向客户端输出响应的请求生效）。
- **会话粘性与并发隔离**：支持连续对话固定渠道与密钥（见 [会话粘性](docs/conversation-affinity.md)）；支持按「渠道 × 密钥」独立限并发、满额优先切空闲密钥（见 [渠道并发限制](docs/channel-concurrency-limit.md)）。
- **模型双入口与定时关闭**：公开映射名与上游原始名均可直接路由；支持按「渠道 × 模型」配置星期与时段自动摘除（见 [渠道模型定时关闭](docs/model-closed-windows.md)）。
- **多协议余额与额度查询**：支持 OpenAI 官方（按 `OpenAI-Organization` / `OpenAI-Project` 归因）、OpenRouter、Sub2API、NewAPI、硅基流动、七牛云、智谱/火山/Codex/WorkBuddy 等上游余额、额度与自动签到查询。

### 3. 统一模型计费、提示缓存隔离与成本可视化

- **公开模型统一定价**：按公开模型维护费率（区分输入、缓存读、缓存写、输出、图像输入、音频输入/输出与按次计费），支持价格源自动同步（如 OpenRouter / NewAPI）与峰谷分时定价（见 [价格同步](docs/price-sync.md)、[分时定价](docs/time-based-pricing.md)）。
- **用户级提示缓存隔离**：默认剥离客户端缓存字段并注入按「用户 + 模型 + 渠道 + 密钥」生成的稳定缓存键，提供 `stable` / `off` / `passthrough` 三态控制，避免多用户串桶并兼容严格白名单上游（见 [提示缓存字段处置](docs/prompt-cache.md)）。
- **展示货币统一换算**：自动/人工汇率将 USD/CNY 等跨币种渠道费用与余额折算成统一展示货币，库内原始结算金额保持不变（见 [展示货币与汇率换算](docs/currency-display.md)）。
- **清晰财务口径**：失败请求零扣费并保留真实计费快照；用户自有渠道与平台公共渠道独立记账（见 [失败请求计费口径](docs/failed-request-cost.md)、[自有渠道余额与用量](docs/own-channel-billing.md)）。

### 4. 安全治理、可观测性与分布式集群

- **双轨认证与权限隔离**：`/v1/*` 使用 AiFerry 签发的 `sk-...` Bearer 访问密钥（历史 `af_...` 仍兼容），支持总预算、日预算、过期时间、可用模型与渠道分组隔离；`/api/admin/*` 使用 Casdoor OAuth2 登录与 30 天滑动续期 Redis Session，所有启用用户可进入控制台，管理写操作由管理员角色校验拦截。
- **全链路可观测**：仪表盘支持自动单位换算（K/M/B/T 与毫秒/秒/分/时）与分模型成本分布；用量日志记录首字耗时、缓存命中、模型健康分、计费快照与多跳重试轨迹；内置模型质量观测、敏感词与数据脱敏、请求防火墙、邮件余额/异常告警及计划任务可视化（见 [计划任务可视化](docs/scheduled-tasks.md)）。
- **分布式集群模式**：一主多从架构，主节点承载 MySQL、Redis 与控制台，子节点仅跑 `/v1` 转发并通过内置 SQLite 缓存配置镜像、定时回传用量与账务（见 [分布式集群](docs/cluster.md)）。

---

## 快速开始

### 1. 准备环境变量

复制 [`.env.example`](.env.example) 为 `.env` 并填写配置（`.env` 已被 Git 与 Docker 构建上下文忽略，严禁提交）：

```text
MYSQL_HOST / MYSQL_PORT / MYSQL_DATABASE / MYSQL_USER / MYSQL_PASSWORD
REDIS_ADDR / REDIS_PASSWORD
CASDOOR_ENDPOINT / CASDOOR_CLIENT_ID / CASDOOR_CLIENT_SECRET
AIFERRY_ADMIN_ROLES
```

> **安全提醒**：渠道密钥、管理密钥、Codex 凭据、代理地址与 SMTP 密码均明文存库，请务必将 MySQL 与 Redis 限制在内网环境，不要暴露公网端口，并使用最小权限数据库账号。

### 2. 配置 Casdoor 回调地址

回调地址根据请求的 `Host` 与 `X-Forwarded-Proto` 自动生成，请在 Casdoor 应用的 **Redirect URLs** 中添加：

```text
https://your-aiferry.example.com/auth/casdoor/callback
```

- AiFerry 使用 Casdoor `uid`（缺失时使用 `id`）作为唯一外部身份，不按邮箱关联账户；OAuth `state` 保存在 Redis 并与 HttpOnly Cookie 双重校验。
- 登录会话有效期固定 30 天并随请求滑动续期，不再支持通过环境变量覆盖。
- 经 Nginx / Caddy 等反向代理部署时，必须透传 `Host` 与 `X-Forwarded-Proto`。

### 3. 启动服务（Docker Compose）

生产环境直接拉取 Docker Hub 正式镜像 `docker.io/ayflying/aiferry:<版本>`（或 `latest`），无需在服务器编译：

```bash
docker compose pull aiferry
docker compose up -d --no-deps aiferry
```

如需在本地 Compose 网络中一并启动 MySQL 8.4 与 Redis 7.4，先在 `.env` 配置好镜像版本后执行：

```bash
docker compose --profile local up -d
```

- 默认宿主机监听：`http://localhost:38517`（容器内监听 `8080`）
- 健康检查接口：`GET http://127.0.0.1:38517/healthz`（返回运行 `version` 与 `revision`）

### 4. 可选配置：分布式集群与报文留存

**分布式集群（默认关闭）**：不设置 `AIFERRY_ROLE` 与 `AIFERRY_CLUSTER_SECRET` 时为标准单机模式。启用集群时配置：

```text
AIFERRY_CLUSTER_SECRET   # 主从一致，至少 32 字节
AIFERRY_ROLE=worker      # 子节点设为 worker，主节点不设
AIFERRY_MASTER_URL       # 子节点指向主节点地址
AIFERRY_NODE_NAME        # 子节点唯一名称
```

**请求报文留存（默认关闭）**：启用 `PAYLOAD_LOG_ENABLED=true` 时，已尝试上游的请求（含所有候选失败及 4xx 透传分支）会把脱敏后的收发报文落盘至 `PAYLOAD_LOG_DIR`（默认 `/app/data/relay-payloads`）。每小时清理任务会同时按 `PAYLOAD_LOG_MAX_FILES`（默认 `9999`）与 `PAYLOAD_LOG_MAX_BYTES`（默认 `512MB`）双限额从最旧文件开始回收，并始终保留最新一份现场文件。

---

## 专题文档索引

| 分类 | 文档 | 说明 |
| --- | --- | --- |
| **协议与模型** | [协议自动转换](docs/protocol-conversion.md) | Chat Completions / Responses / Anthropic Messages 四向转换与开关 |
| | [模型能力元数据](docs/model-metadata.md) | `/v1/models` 扩展字段、自动同步与手动覆盖 |
| | [模型双入口路由](docs/model-route-both-names.md) | 公开映射名与上游原始名同时可路由 |
| | [模型映射批量公开名](docs/model-alias-batch.md) | 批量配置「上游模型 → 公开名」映射 |
| | [思考字段与正文污染守卫](docs/reasoning-echo.md) | thinking 透传规则与协议标记污染拦截 |
| | [Rerank 重排中转](docs/rerank-api.md) | `/v1/rerank` 调用方式与上游适配 |
| | [视频生成适配层设计](docs/video-adapter.md) | `/v1/videos` 与 MiniMax / 火山方舟视频适配器 |
| | [developer 角色兼容层](docs/developer-role-compat.md) | 上游不识别 `developer` 角色时的过渡兼容说明 |
| **路由与容错** | [会话粘性](docs/conversation-affinity.md) | 连续对话固定渠道与密钥，提高缓存命中与稳定性 |
| | [渠道级提示缓存字段处置](docs/prompt-cache.md) | `stable` / `off` / `passthrough` 三态缓存键策略 |
| | [渠道并发限制](docs/channel-concurrency-limit.md) | 按「渠道 × 密钥」隔离的并发上限与排队机制 |
| | [渠道模型定时关闭](docs/model-closed-windows.md) | 按星期与时段自动从路由摘除指定渠道模型 |
| | [流式失败切换与截断收尾](docs/stream-failure-handling.md) | 流式响应中断成因、重试边界与错误收尾事件 |
| | [渠道强制代理出口策略](docs/channel-proxy-policy.md) | 渠道出口代理安全约束与连通性测试 |
| | [请求体上限说明](docs/request-body-limits.md) | 请求体大小限制与 `Unable to read request body` 排查 |
| **渠道适配** | [WorkBuddy 渠道适配与消息兼容](docs/workbuddy-channel.md) | 积分/签到、11128 风控改词、11148 工具历史清洗与稳定会话头 |
| | [Codex 渠道](docs/codex-channel.md) | 官方 Codex 套餐接入范围、设备码登录与额度查询 |
| | [OpenCode Zen 免费渠道限制](docs/opencode-free-limits.md) | OpenCode Zen 免费池限制与排查记录 |
| | [渠道组织 / 项目标识](docs/channel-organization-identity.md) | OpenAI `OpenAI-Organization` / `OpenAI-Project` 头与成本过滤 |
| | [渠道类型 / 价格源地址解析规则](docs/channel-endpoint-paths.md) | 相对路径与完整 URL 的拼接规则 |
| **计费与财务** | [价格同步与计费表达式](docs/price-sync.md) | 上游价格源同步、跳过项与费率表达式 |
| | [分时定价](docs/time-based-pricing.md) | 基于时段条件切换峰谷费率（如 DeepSeek 峰谷价） |
| | [展示货币与汇率换算](docs/currency-display.md) | 多币种渠道统一折算展示与兜底汇率 |
| | [账单查询 API](docs/billing-api.md) | OpenAI 兼容 `/v1/dashboard/billing/*` 接口说明 |
| | [失败请求计费口径](docs/failed-request-cost.md) | 失败零扣费与真实成本快照展示逻辑 |
| | [自有渠道余额与用量](docs/own-channel-billing.md) | 用户自建渠道与平台公共渠道的计费边界 |
| **运维与集群** | [分布式集群](docs/cluster.md) | 主从架构、SQLite 配置镜像、用量回传与幂等保障 |
| | [计划任务可视化](docs/scheduled-tasks.md) | 后台定时任务统一登记、状态监控与新增规范 |

---

## 本地开发与发布

### 基础检查

```powershell
go test ./...
pnpm --dir frontend run typecheck
pnpm --dir frontend run test:run
pnpm --dir frontend run build
```

- DAO、DO、entity 须由 `gf gen dao` 生成，禁止手工修改；数据库迁移与集成测试请使用隔离库，严禁使用生产凭据。

### 版本与镜像构建

- 根目录 `VERSION` 是唯一发布版本来源（`主版本.次版本.补丁版本`），在每次发布提交前手动递增补丁位并与代码改动一并提交至 `main`。
- 推送后由 GitHub Actions 自动编译后端二进制、打包前端静态资源与迁移文件，并向 Docker Hub 推送 `docker.io/ayflying/aiferry:<版本>` 与 `latest` 标签。
- 部署上线后，请核验 `GET /healthz` 返回的 `version` 与 `revision` 与本次提交一致。

---

## 致谢与协议

项目设计参考了 [QuantumNous/new-api](https://github.com/QuantumNous/new-api) 和 [Wei-Shaw/sub2api](https://github.com/Wei-Shaw/sub2api) 的协议与产品边界，未复制其 AGPL-3.0 实现代码；其他第三方声明见 [THIRD_PARTY_NOTICES.md](THIRD_PARTY_NOTICES.md)。

AiFerry 基于 [MIT License](LICENSE) 开源。
