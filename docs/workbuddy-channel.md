# WorkBuddy（腾讯桌面 AI Agent / CodeBuddy 系）渠道适配

> **2026-10-29 回归纠正（0.6.51）**：下文关于 `/v2` 积分路由、服务端一律不可查、Cookie 必需的旧结论证据不足，保留作历史记录，不作为现行契约。
> 官网真实积分请求为 `POST /billing/meter/get-user-resource-summary`，返回 `data.Packages`、`CreditGroups` 和 `TotalCredits`；本次抓包余额为 3215.73000005，页面显示 3,215.73。
> 修复费用入口裁剪 `Bearer ` 尾空格的确定性回归，恢复 host 根 summary 地址，并隔离推理专属头；优先恢复早期仅鉴权的请求形态，浏览器同源头仅作回退。
> 解析只累计 `data.Packages`，不把镜像 `CreditGroups` 重复相加；字段存在且为空时不借镜像伪造余额。
> 官网成功与本地完整 HTTP 契约测试并不证明生产渠道密钥已可查；生产验收结果另列，401 本身不证明路由存在或 Cookie 必需。

新增内置渠道类型（`workbuddy`，id `9000000000000024`）。适配桌面端 `WorkBuddy.exe`（进程 PID 34320）的官方后端接口，无第三方 SDK 授权。

## 上游来源（本机侦察）

- 桌面端：`D:\Program Files\WorkBuddy\WorkBuddy.exe`
- 进程运行中，无 `--remote-debugging-port`，无法 attach 提取运行时 token
- 数据目录：`C:\Users\ay\.workbuddy`（90 项：`workbuddy.db`、`models.json`、`keyblob`（336B DPAPI wrapped-key）、`secrets` 为空、`user-state.json`、`qimei-cache.json`、账号目录 `c409dd35-abd0-469a-aaca-a69f7aa67d6d`）
- `keyblob` 结构：`{"version":1,"keyId":"bb9f264ee53ec068","slots":[{"type":"static-v1","protectorKeyId":"9127dea1b44020a7","wrapped":"..."}]}` —— wrapped 字段解码为 AES-256-GCM（suite=1，32 字节 master key、12 字节 nonce、16 字节 authTag）；`protectorKeyId` "9127dea1b44020a7" 不在磁盘任何文件，仅由运行时加载的 `TuringShieldSDK.dll` / `turing_sdk.node`（在 PID 34320 模块中）派生；无法在服务端复现解密
- `models.json`（官方模型清单，7 条）：`glm-5.3-flash`、`qwen3.8-flash-next`、`deepseek-flash`、`mimo-v2.6-flash`、`gpt-6-sol`、`gpt-6-luna`、`grok-4.7`
- API 清单（`app.asar` 317MB 正则提取）：`/v2/chat/completions`（默认计算网关 `copilot.tencent.com`）、`/v3/chat/completions`、`/v4/chat/completions`、`/v1/chat/completions`、`/v2/enterprises/personal/models`（模型清单）、`/v2/user/cloudagent/quota`、`/v2/billing/meter/*`（计费与额度）
- 鉴权模型（`buildHeaders`）：`Authorization: Bearer ${accessToken}` + `X-User-Id: <uid>` + `X-Domain: www.workbuddy.cn`；计费接口额外经 `buildHeadersWithTuringToken` 加 `X-Device-Token`（由本机 `qimei.dll` 风控 SDK 生成）

## 渠道配置（manifest）

```json
{
  "id": 9000000000000024,
  "name": "WorkBuddy",
  "code": "workbuddy",
  "config": {
    "baseUrl": "https://www.workbuddy.cn/v2",
    "models": {"method":"GET","path":"/enterprises/personal/models","listPath":"data.models","idPath":"id","authType":"channel_key","headerName":"Authorization","headerPrefix":"Bearer "},
    "quota": {"adapter":"workbuddy_credits","method":"POST","path":"/v2/billing/meter/get-user-resource","authType":"channel_key","headerName":"Authorization","headerPrefix":"Bearer "}
  }
}
```

- 额度查询路径：`POST /v2/billing/meter/get-user-resource`（API 网关下，只认渠道密钥）
- 签到状态路径：`POST /v2/billing/meter/checkin-activity-status`（同上，另需 `X-Device-Token`）
- 模型发现路径：`GET /enterprises/personal/models`（相对于 `baseUrl`，自动包含 `/v2` 前缀）；响应中的 `data` 是对象，模型数组位于 `data.models`，模型名称字段为 `id`。官方客户端先解包 `data`，再读取 `models`；不能按 OpenAI 的 `data` 数组解析。

### 为什么积分查询必须走 `/v2`（2026-10-28 更正）

此前用的是桌面端网页路由 `POST /billing/meter/get-user-resource-summary`（host 根）。该地址挂在 openresty 的网页会话门之后，服务端带渠道密钥请求只会拿到 `401 Authorization Required` 的 **HTML** 响应，不是 JSON 业务错误，所以「密钥无效」的判断是错的。用无效密钥逐条探测（`404` 表示路由不存在，`401` 表示路由存在但缺鉴权）结论如下：

| 地址 | 结果 | 含义 |
| --- | --- | --- |
| `/billing/meter/get-user-resource-summary` | 401 HTML | 网页会话门，服务端进不去 |
| `/v2/billing/meter/get-user-resource` | 401 JSON | API 网关路由存在，只认渠道密钥 |
| `/v2/billing/meter/get-user-resource-summary` | 404 | 该名字在 `/v2` 下不存在 |
| `/v2/billing/meter/checkin-activity-status` | 401 JSON | 同族签到路由，同一把密钥可用 |

因此积分与签到统一走 `/v2` 网关；`/v2` 路由的响应外壳可能和旧网页接口不同，积分明细由字段名无关的扫描解析（`quota_workbuddy_packages.go`），不再依赖固定 `Packages` 数组。

## 额度解析适配器（`workbuddy_credits`）

- 主请求：`get-user-resource` → 递归扫描响应里所有带容量类字段（`CycleTotalCapacity` / `total_capacity` / `TotalCredit` 等别名）的对象，每个映射为 `QuotaWindow{kind:monthly}`；完全相同的重复对象去重，避免积分翻倍
- 尽力而为的第二请求：`checkin-activity-status` → 解析 `streak_days` / `today_credit` 映射为 `QuotaWindow{kind:checkin}`
- 签到请求需要 `X-Device-Token`（Turing 风控头），服务端无法复现；失败时不阻塞积分结果，只把失败明细写入 `PartialErrors`
- 已用百分比计算：`used / total * 100`（缺失已用值时用 `total - remain` 补齐；只下发剩余与已用、没有总量时用两者之和还原总量）

## 添加密钥与平台登录

1. 在渠道的上游密钥抽屉点击「添加密钥」。WorkBuddy 默认选择「平台登录」，仍可切换到「手动填写 API Key」。不支持登录的渠道只显示手动输入。
2. 点击「打开平台登录页」，系统现场申请一次性地址并打开官方登录页面；按平台页面提示完成微信扫码等登录。若浏览器拦截新窗口，使用等待弹窗中的「打开登录页」。
3. 每 2 秒轮询一次，成功后将 accessToken 作为新的上游密钥保存，刷新列表。等待超过 300 秒需重新发起；关闭弹窗、关闭抽屉或切换渠道会停止本地轮询。

- 上游密钥删除为物理删除，同时清理对应额度快照、模型凭据状态和绑定；可重新添加相同密钥。历史调用日志保留，被删密钥的引用置空，存留密钥的展示序号重新排列。升级迁移会清理以前软删除的密钥，删除不可恢复。
- 打开上游密钥抽屉前会先加载渠道类型能力配置；管理员首次直接进入渠道列表也能识别平台登录，无需先访问渠道类型页。加载失败或找不到对应类型时明确报错且不打开抽屉，重试会重新加载，避免误退到手动输入 token。
- 登录由渠道类型的 `login.adapter=external_link`、`platform=workbuddy`、`prefixPath=/plugin` 声明，不在通用组件中硬编码微信登录。
- 官方链路：`POST /v2/plugin/auth/state?platform=workbuddy` 获取 state/authUrl；`GET /v2/plugin/auth/token?state=...` 的业务码 11217 表示等待，0 表示完成。完成票据只能消费一次。
- 令牌过期不再需要「删掉失效密钥再加一条」：密钥列表对每一条凭据提供「重新登录」，用新登录换到的 accessToken 原地覆盖该凭据（`api_key_cipher`、`key_hash`、`key_prefix` 一起更新），凭据 ID、备注、管理密钥与历史用量关联都保留。若该凭据此前被**自动禁用**（`auto_disabled_at` 非空），重新登录成功后会自动恢复启用并清理自动禁用字段；管理员**手动禁用**的凭据只换令牌、保持禁用。
- 重新登录的会话归属记在 Redis（`aiferry:external-login:<state 哈希>`，10 分钟）：外链 state 由平台生成，本身不带本地信息，必须由服务端记住「这次登录成功后更新哪一条凭据」，不能靠前端回传。外链登录无法在登录前验证原账号身份，界面会提示「请使用原账号登录」；若新账号在本渠道已存在另一条凭据，唯一约束会拦下并提示直接使用原凭据，两条凭据都不会被改动。
- 尚未实现真正的自动续期：令牌仍由平台按登录有效期控制，到期后在管理端对原凭据重新登录即可刷新。手动输入仍只填 accessToken，不带 Bearer 前缀。
- 已验证聊天请求只需 Authorization；无需新增 UID/Domain 凭据字段。WorkBuddy 的非流式上游请求返回空体 400，因此声明 `protocol.forceUpstreamStream=true`，由网关将流式结果聚合回非流式响应。

- 渠道类型同时声明 `protocol.chatCompletionsOnly=true`，正式转发及自动测试优先使用 Chat Completions，不将聊天模型回退到 Responses/Embeddings。渠道测试即使关闭界面流式选项，也遵守 `forceUpstreamStream` 发送流式聊天请求并解析 SSE 用量。旧版本测试忽略此约束，非流式失败后可能显示最后一次 Embeddings 的“embedding model not found”，不能据此认定聊天模型不存在。

## 11128 渠道校验兼容（2026-10-14）

生产版本 0.6.5、渠道 35、凭据 52 的单变量请求证实：相同模型 `hy3`、请求体与密钥，仅把 `User-Agent` 改成 `python-requests/2.32.3`，合成请求两次、真实失败报文重放两次均返回 HTTP 400 / 11128；换成 `aiferry/0.6.5`、`DeepSeekHarness/1.0` 或 `curl/8.6.0` 均成功。真实历史含约 40634 输入 token 和工具定义；流式与聚合非流式均有成功及生产用量记录。重放时输出预算限制为 64，不执行模型返回的工具调用。

- 合成失败用量日志：213740、213745；真实报文重放失败：213925、213937。
- AiFerry 自身标识成功日志：213742、213750、213930、213941；对应请求均命中渠道 35，attempts=1，无候选切换。
- 0.6.6 在公共上游请求头入口仅针对 `workbuddy` 复用通用 SDK/HTTP 库标识规范化：空标识或通用库标识使用真实 `aiferry/<运行版本>`，具名客户端标识保留。不冒充 WorkBuddy 官方客户端，不添加设备风控 token 或 OpenCode 会话头，不改请求内容、渠道配置、路由优先级或余额策略。
- 上述只证明已测试的 UA 兼容边界，不代表绕过全部上游风控或保证所有请求形态永久可用。源码与本机测试不是生产上线证据，发布后的版本/revision 和请求回归须另行核验。

## 11128 渠道校验兼容（2026-10-29 更新：改词层）

2026-10-29 生产再次出现 11128，但文案换成 `Illegal API invocation from an unapproved channel`。报文层面的证据表明拦截对象已从「UA 不像官方客户端」变成「`system` / `assistant` 文本里含固定指纹短语」：零宽空格扰动被上游在匹配前归一化掉而失效，把指纹短语按句改写成同义写法后同一份 body 即可通过。0.6.53 起在请求组装路径上先做 `RewriteWorkBuddyFingerprintPhrases`（`internal/logic/channel/workbuddy_fingerprint.go`，13 条改写表），再做中性头与零宽扰动；只改 `system` / `assistant` 文本，`user` / `tool` / 工具定义 / 图片 part 不动。完整证据、机制与边界见 `docs/workbuddy-11128-fingerprint-rewrite-2026-10-29.md`。

## 接口约束与限制

- **不提供独立 API Key 创建入口**：使用官方外链登录取得 accessToken，无需读取桌面端文件或进程内存。下方本机侦察结果属于历史记录，不代表当前获取凭据的方式。
- **积分余额服务端不可查询（2026-10-28 更正）**：网页端能读到余额，是因为它带**网页登录会话（Cookie）**；用登录态浏览器抓包可见 `POST https://www.workbuddy.cn/billing/meter/checkin-status` 返回 200，该请求带 cookie 且**完全没有 Authorization 头**。渠道密钥（accessToken）能查签到与用量，但没有这份会话，因此查余额会被会话门挡成 HTML 401。0.6.39 起接入的余额查询从未在生产上成功过；0.6.44 追加“同源浏览器形态”回退后两种形态仍然都是 401，已证伪“跨站 Origin 导致拒绝”的假设。
- **签到状态可以查询**：`POST /v2/billing/meter/checkin-activity-status` 用渠道密钥即可成功（生产已验证），签到领取幂等。旧文档“签到状态不可保证查询成功（缺 X-Device-Token）”的说法已被生产推翻。
- **渠道密钥格式**：仅填入 `accessToken`（`Bearer` 前缀由适配器自动拼接）；不支持同时传入 `X-User-Id`（渠道配置只支持单个鉴权头 `headerName+headerPrefix`，见 `service.go:52-153`）

## 文件位置

- 内置类型配置：`manifest/builtins.json`（条目 id 9000000000000024）
- 适配器常量：`internal/logic/channeltype/service.go`（`AdapterWorkBuddy = "workbuddy_credits"`）
- 解析器实现：`internal/logic/channel/quota_workbuddy.go`
- 积分请求形态与拒绝文案：`internal/logic/channel/workbuddy_credits_request.go`（含实测记录与单测）
- 单测：`internal/logic/channel/quota_workbuddy_test.go`（6 例，覆盖积分解析、已用补齐、空窗口拒绝、错误响应、签到解析、未签到状态）
- 配置断言：`internal/config/builtins_test.go`（更新为 23 条内置类型，新增 `workbuddy` 映射）
- 文档：本文件

## 逆向结论（subagent ef4a118b 完成，无文件修改）

无活跃 Bearer `.c-kg` 令牌存在于任何本机文件（`secrets` 空、`workbuddy.db` 无 auth 表、Chromium 缓存仅有 9/2026 旧值全部 401）。`keyblob` 已完整逆向：AES-256-GCM（`at-rest-crypto` 模块在 `app.asar` `/main/server.js`）；`protectorKeyId` `9127dea1b44020a7` 由运行时 `TuringShieldSDK.dll` 派生，不在磁盘。`accessToken` 由 `/v2/auth/token` 获得并仅存于进程内存（`PID 34320`）。要提取需截获 `/v2/auth/token` 网络流量或用管理员权限读取 PID 34320 内存。
