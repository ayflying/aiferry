# WorkBuddy 渠道适配与消息兼容

内置渠道类型 `workbuddy`（ID `9000000000000024`，配置位于 `manifest/builtins.json`），用于对接 WorkBuddy 官方对话、模型发现与签到/积分接口。

## 来源与声明

消息兼容层参考 [dsh-connect-workbuddy](https://github.com/dingminhua/dsh-connect-workbuddy)（固定提交 `4cdba8a37b277a465b754328737f580254552d34`，源文件 `src/upstream.ts`），MIT 许可证全文见 [第三方声明](../THIRD_PARTY_NOTICES.md)。Go 移植和 AiFerry 接线由本项目独立维护。

## 接口配置与约束

- **模型发现**：`GET /enterprises/personal/models`（基于 `baseUrl` `https://www.workbuddy.cn/v2`），响应模型数组在 `data.models`，模型 ID 字段为 `id`。
- **凭据来源**：通过官方外链登录取得 `accessToken` 存入渠道密钥，由适配器自动拼接 `Authorization: Bearer <accessToken>`；无需读取桌面端文件或进程内存。
- **积分与签到**：
  - 费用适配器显式声明为 `"costs": { "adapter": "none" }`，仅提供积分/额度入口（`AdapterWorkBuddy = "workbuddy_credits"`）。
  - 官网真实积分汇总接口为 `POST /billing/meter/get-user-resource-summary`（解析只累计 `data.Packages`，不重复叠加镜像 `CreditGroups`，字段为空时不伪造余额），优先仅带鉴权形态，浏览器同源头仅作回退。
  - 每日签到状态与领取接口通过渠道密钥调用，幂等；由后台定时任务（`workbuddy_checkin_job.go`，每天 06:00 执行，启动 90 秒后补跑一次）与手动额度查询共用 `claimWorkBuddyCheckin`。

## 消息兼容与 11128 风控适配

仅对 `workbuddy` 渠道的上游 `/chat/completions` 请求生效（Responses 等协议先经协议转换层转成 Chat，再执行本处理）；其他渠道不变：

1. **请求头规范化**：对空 `User-Agent` 或通用 HTTP/SDK 库标识使用真实 `aiferry/<运行版本>`，具名客户端标识保留，不伪造官方客户端身份或设备风控头。
2. **指纹改词（`workbuddy_fingerprint.go`）**：在请求组装阶段执行 `RewriteWorkBuddyFingerprintPhrases`，将 `system`/`developer`/`assistant` 文本（含省略 `type` 的文本 part）中的已登记渠道指纹短语（去除改写目标里的 `DeepSeek Harness` 品牌词，补齐 Web GUI 第二句与 runtime context checkout 句）及第三方 CLI 身份行正则改写为等价表述，不修改 `user`/`tool` 消息、工具定义与图片 part。
3. **消息结构与零宽扰动（`workbuddy_body.go`）**：
   - 将 `developer` 角色规范化为 `system`，缺失首条 `system` 时补默认开场；
   - 对命中身份前缀或身份从句（`IDENTITY_CLAUSE`）的 `system`/`assistant` 文本执行幂等中性化与 U+200B 零宽空格打断；
   - 首跳即执行扰动，避免原始体触发分钟级拦截窗口；最后候选遇到 `11128` 仅做短退避（2s / 8s），长窗口交由「模型 × 密钥」组合冷却兜底。

> 风险提示：WorkBuddy 接口并非稳定公开 API，上游可能随时调整风控或接口形态；本适配仅在当前协议边界内保持兼容，不保证账号或接口持续可用。

## 相关代码与测试

- 内置类型配置：`manifest/builtins.json`（ID `9000000000000024`）
- 适配器常量：`internal/logic/channeltype/service.go`（`AdapterWorkBuddy`）
- 积分与签到：`internal/logic/channel/quota_workbuddy.go`、`workbuddy_credits_request.go`、`workbuddy_checkin_job.go`
- 消息兼容与改词：`internal/logic/channel/workbuddy_body.go`、`workbuddy_fingerprint.go`
- 单测：`internal/logic/channel/quota_workbuddy_test.go`、`workbuddy_*_test.go`
