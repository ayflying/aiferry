# AiFerry 工作规则

## 开发与安全

- 默认使用中文沟通；Git 提交标题和正文必须使用中文，并具体说明改动、原因与验证结果。
- 后端使用 GoFrame v2：接口在 `api`，控制器只处理输入输出，业务逻辑在 `internal/logic`；`internal/service` 仅保留通过 `gf gen service` 生成的服务接口。DAO、DO、entity 只能通过 `gf gen dao` 生成，禁止手工修改。
- 前端使用 Vue 3、Element Plus、Pinia 和 Vue Router，管理端保持高密度、全宽布局；模型价格按公开模型维护，渠道只作为同步来源。
- `.env` 包含数据库、Redis、Casdoor、主密钥和渠道密钥，严禁读取输出、提交或复制到源码归档。`.env.example` 只保留脱敏示例。
- 管理端由 Casdoor 保护，只允许管理员和 `AI用户组` 用户登录；登录页不展示准入用户组说明。

## 代码组织

- 手写的生产源码以约 350 行为审查阈值。超过阈值时按业务职责拆分同包文件或 Vue 子组件；生成的 DAO、DO、entity 与测试夹具除外。
- 同一上游请求、鉴权、错误处理、计费计算或缓存逻辑出现两次时，优先提取领域内帮助方法；不要复制后只改字符串或字段名。
- 前端出现两处以上相同的工具按钮、状态展示、表单区块或异步交互时，创建 `frontend/src/components` 下的无业务副作用组件复用。页面组件负责数据加载与业务编排，组件负责可视化和事件发出。
- 拆分必须保持已有 API、错误语义和 Redis/数据库行为不变；先在本机运行 Go 与 Vue 基础检查，再提交重构。

## 基础检查与发布

- 基础测试在本机执行（Go 单元测试、Vue 类型检查和前端测试）；使用已有工具链，不为验证安装 MySQL 或 Redis。正式版本由 GitHub Actions CI 构建并推送镜像，不再要求同步源码到远程构建机。
- DAO、DO、entity 与服务接口仍须使用 GoFrame 生成工具生成，禁止手工修改；生成所需数据库连接不得使用生产凭据。
- 本机基础测试不等于生产验收；提交推送后检查 CI 结果。生产部署是独立操作，未经本次明确授权不更新容器。
- 宿主机服务端口固定为 `38517`，容器内仍监听 `8080`。部署后验证 `http://127.0.0.1:38517/healthz`。
- 生产 Compose 只能引用 `docker.io/ayflying/aiferry:<版本>`，不得包含 `build`。运行前执行 `docker compose pull aiferry`，再执行 `docker compose up -d --no-deps aiferry`。国内宿主机直连 `ghcr.io` 会反复超时，正式镜像只由 CI 推送到 Docker Hub；`ghcr.io/ayflying/aiferry` 仅残留集群隔离测试标签，不得作为生产部署来源。
- 桥接是独立镜像仓库 `docker.io/ayflying/aiferry-bridge:<版本>`（版本号与主服务同步，另有 `latest`），不得再用 `aiferry:<版本>-agy-bridge` 这类标签后缀——仓库内自定义标签在部分镜像加速站拉不下来。桥接镜像不含任何官方 CLI：官方 `agy` 由容器启动时从 Google 官方清单拉到可写卷并定期自更新，升级 CLI 不需要重新构建桥接镜像。
- Antigravity 账号登录只能走「桥接自己跑官方客户端 OAuth 2.0 + PKCE，管理端网页授权后粘回回调地址」这条路：官方 CLI 1.1.15 起未登录时不再输出授权地址，容器内交互式执行 CLI 登录已经不可用，不得改回去。Google 的令牌只落桥接卷，AiFerry 不保存、不回显。新增账号由 AiFerry 后端生成随机桥接令牌，并持独立签发密钥（`AGY_BRIDGE_PROVISION_SECRET`）经 `POST /v1/accounts` 鉴权建号，不得退回到无鉴权自动登记或让用户手工找令牌再粘贴。

## 版本与镜像

- 根目录 `VERSION` 是唯一发布版本来源，当前值以该文件内容为准，格式固定为 `主版本.次版本.补丁版本`。
- **版本号由开发者在每次提交发布前手动递增根目录 `VERSION` 文件**（补丁位 +1），并把 VERSION 与代码改动放进同一个提交。CI 不再自动递增，也不再回推 bump 提交——避免每次推送后远端多出一个提交、下次推送还需 rebase 的冗余流程。
- 本机基础测试通过后，选择性暂存本次文件，创建详细中文提交并推送 `main`，由 CI 构建版本镜像与 `latest`。`hack/release.ps1` 是历史远程发布脚本，本流程不使用。
- 根目录 `Dockerfile` 必须是完整构建（后端二进制 + `manifest` 迁移 + 前端静态资源）。禁止改成「只替换 `/app/web`、后端 `FROM` 某个固定版本」的前端独立发布：那样后端代码永远不会重新编译，版本标签与后端内容脱节，`/healthz` 会长期停在旧版本，而 CI 依然全绿。发布后须核对 `/healthz` 的 `version` 与 `revision` 是否等于本次提交。
- 镜像仓库凭据由 CI Secrets 管理，不得写入源码或 `.env`。
- 提交后核验 CI 结果；镜像构建成功不代表生产已部署。仓库没有远端时不得自行推送；已有 `origin` 后推送 `main`。
