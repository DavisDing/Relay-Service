# 依赖升级清单 · 2026-12-17

基线为本地 `4c912fb` 的依赖声明。下表按项目使用的模块路径和正式发行版比较，排除预发布版。工具链、直接依赖和 Actions 的升级后版本与当日核实的稳定版本一致。间接依赖的选择还受父包约束。历史验收记录保留当时的版本。

## 运行与打包

| 组件 | 升级前 | 最新稳定版 | 项目采用与主要影响 |
|---|---|---|---|
| Go | 模块 1.27.0，构建 1.27.3 | 1.27.5 | 模块最低版本、两个 CI 作业和镜像统一。包含 JSON、MIME、HTTP 与运行时修复 |
| Node.js | 22.23.4 | 26.15.0 LTS | CI 和镜像精确锁定，Web 最低版本同步。直接加载可擦除类型的 .ts 文件 |
| Alpine | 3.24 | 3.25 系列 | 使用 node 和 golang 官方镜像的 alpine3.25 标签。最终镜像仍为 scratch |
| pnpm | 11.25.0 | 12.30.0 | 采用 12 月 16 日正式发行版。查询时 npm latest 仍显示 12.29.0。锁文件分别记录 pnpm 自身和项目依赖，保留冻结安装 |
| PostgreSQL | CI 18，部署 latest | 19.0 | CI 使用 postgres:19 的临时库。可选部署、打包元数据和脚本保持 postgres:latest。没有升级现有数据库或复用旧主版本数据卷 |

构建引用见 [Dockerfile](../../deploy/nas/Dockerfile)、[验证工作流](../../.github/workflows/verify.yml) 和 [打包脚本](../../scripts/package-release.sh)。Dockerfile 语法前端、系统 CA 包及 GitHub 托管的 Ubuntu 24.04 runner 由各自渠道维护。外部被监控服务与 Relay 自身发布标签不纳入依赖升级。

## Go 模块

| 直接依赖 | 升级前 | 最新及采用 | 本项目影响 |
|---|---|---|---|
| github.com/jackc/pgx/v5 | 5.11.0 | 5.13.0 | 改进断连重试、异常结果处理和客户端证书重载。存储层继续使用 pgxpool、显式事务和现有连接字符串。文件证书在后续连接时也须可读 |
| golang.org/x/crypto | 0.58.0 | 0.62.0 | 同步系统与文本依赖。argon2.IDKey 调用、盐、参数和口令格式保持不变 |
| gopkg.in/yaml.v3 | 3.0.1 | 3.0.1 | 原模块路径版本不变。网络配置继续使用 Node 树解析及现有长度、深度、别名限制 |
| modernc.org/sqlite | 1.61.0 | 1.64.0 | 修复行扫描、空 BLOB 与关闭连接时的语句清理。沿用 database/sql、单连接和现有事务，不启用新 VFS |

| 间接依赖 | 升级前 | 上游版本 | 本次采用与原因 |
|---|---|---|---|
| github.com/jackc/puddle/v2 | 2.2.2 | 2.2.4 | 2.2.4，修复连接池关闭或重置后仍完成的资源创建 |
| github.com/ncruces/go-strftime | 1.1.0 | 1.2.1 | 1.2.1，SQLite 依赖链的时间格式化 |
| golang.org/x/sync | 0.24.0 | 0.25.0 | 0.25.0，满足 x/text 的同步原语依赖 |
| golang.org/x/sys | 0.49.0 | 0.51.0 | 0.51.0，满足 x/crypto 的系统接口依赖 |
| golang.org/x/text | 0.43.0 | 0.45.0 | 0.45.0，同步文本处理和工具依赖 |
| modernc.org/libc | 1.79.0 | 1.83.2 | **1.80.1**，遵循 SQLite 驱动要求，精确匹配该驱动的 go.mod |
| modernc.org/memory | 1.12.1 | 1.13.2 | 1.13.2，纯 Go 内存管理 |
| github.com/dustin/go-humanize | 1.1.0 | 1.1.0 | 不变 |
| github.com/google/uuid | 1.6.0 | 1.6.0 | 不变 |
| github.com/jackc/pgpassfile | 1.0.0 | 1.0.0 | 不变 |
| github.com/jackc/pgservicefile | 5a60cdf6a761 | 无正式标签 | 沿用 pgx 指定的伪版本 |
| github.com/mattn/go-isatty | 0.0.24 | 0.0.24 | 不变 |
| github.com/remyoudompheng/bigfft | 24d4a6f8daec | 无正式标签 | 沿用 SQLite 指定的伪版本 |
| modernc.org/mathutil | 1.7.1 | 1.7.1 | 不变 |

完整模块路径和伪版本见 [go.mod](../../server/go.mod)。[go.sum](../../server/go.sum) 还包含工具及测试依赖的校验记录，包含随 x/text 变化的 x/mod、x/tools 以及随 SQLite 变化的 cc、ccgo。校验记录本身不代表这些工具会打入服务端镜像。

## Web

| 组件 | 升级前 | 最新及采用 | 引用与打包变更 |
|---|---|---|---|
| react、react-dom | 19.2.0 | 19.3.1 | 配套更新渲染器和 scheduler，保留 createRoot 入口和组件静态渲染 |
| @types/react | 19.2.2 | 19.3.4 | 与 React 19.3 类型配套，更新 csstype |
| @types/react-dom | 19.2.2 | 19.3.0 | 锁定对应的 React 类型 peer |
| typescript | 5.9.3 | 7.0.2 | 原生 tsc 继续做严格类型检查。移除路由及三份回归脚本对 transpileModule 的依赖。显式加载 vite/client 样式声明 |
| vite | 7.3.7 | 8.4.4 | 通过 Rolldown、Oxc 和 Lightning CSS 处理构建。显式保留 Chrome 107、Edge 107、Firefox 104 和 Safari 16 的原构建目标 |

| 传递依赖 | 升级前 | 锁定结果 | 原因 |
|---|---|---|---|
| scheduler、csstype | 0.27.0、3.2.3 | 0.28.0、3.2.4 | 配套 React DOM 与 React 类型 |
| postcss、source-map-js | 8.5.31、1.2.2 | 8.5.35、1.3.0 | 跟随 Vite 和 PostCSS |
| nanoid | 3.3.20 | 3.3.20 | 最新 6.0.2。PostCSS 约束为 ^3.3.20，不强制跨主版本覆盖 |
| esbuild、rollup | 0.28.2、4.65.0 | 移除 | 两者最新分别为 0.28.2、5.0.0。当前 Vite 8 构建不再需要这两个包。清除其平台包、@types/estree 1.0.9、@napi-rs/lzma-linux-x64-gnu 1.5.1 和 esbuild 安装许可 |
| rolldown、@oxc-project/types、@rolldown/pluginutils | 无 | 1.5.1、0.163.0、1.1.2 | Vite 8 编译与打包 |
| lightningcss、detect-libc | 无 | 1.33.0、2.1.2 | CSS 处理与原生包选择 |
| napi-windows-process-start-time | 无 | 0.1.0 | Vite 可选平台依赖 |
| fdir、fsevents、picocolors、picomatch、tinyglobby | 6.5.0、2.3.3、1.1.1、4.0.7、0.2.17 | 不变 | 按上游依赖范围保留 |

[锁文件](../../web/pnpm-lock.yaml) 按操作系统、CPU 和 libc 分列可选二进制包。上表按父包归组。路由检查读取真实 TSX 模块，渲染回归在同一 Vite 模块图中复用 API 错误类型。API 测试为每个用例分配独立模块 URL，日照测试直接导入 TypeScript。输出目录仍为 `server/internal/webui/dist`。

## GitHub Actions

| 组件 | 升级前 | 最新及采用 | 作用 |
|---|---|---|---|
| actions/checkout | 7.0.1 | 7.0.1 | 保持精确提交检出 |
| actions/setup-go | 7.0.0 | 7.1.0 | 支持 Go 原生版本语法和环境变量输出。两个作业安装同版 Go |
| actions/setup-node | 7.1.0 | 7.2.0 | 改进版本清单获取与预发布版过滤。项目锁定 Node 26 |
| docker/setup-buildx-action | 4.0.0 | 4.4.1 | 显式指定端点时跳过 BuildKit 预拉取。验证、持续集成与发布共用同版操作 |
| docker/login-action | 4.0.0 | 4.8.0 | 调整 Docker Hub OIDC 有效期。两条 GHCR 发布路径继续使用原登录方式 |
| docker/build-push-action | 7.4.0 | 7.4.0 | 保留双架构构建和现有推送条件 |

工作流均使用完整提交 SHA。对照 [CI](../../.github/workflows/ci.yml)、[验证](../../.github/workflows/verify.yml) 与 [发布](../../.github/workflows/release.yml) 中的版本注释可定位每项引用。

## 核对依据

- 版本来源为 Go 发布记录与模块元数据、npm 包元数据、GitHub 正式发布标签、Docker 官方镜像清单。镜像标签和 npm 分发标签可能随时间变动。
- pgx 采用 v5.13.0 标签的 CHANGELOG 和 go.mod，SQLite 依据 v1.64.0 标签的 go.mod 与 doc.go 选择 libc。Go 新增校验记录取自相应依赖及公开消费者的 go.sum。实际模块内容由 Actions 下载验证。
- pnpm 自身的记录与 pnpm/pnpm 的 12.30.0 锁记录一致。应用包按 Vite、React、TypeScript 的发行清单选择，并从上游及公开锁文件核对完整性字段。本次未在本地运行包管理器生成锁文件。
- Actions 按各仓库对应标签的提交固定，已核对标签和固定提交中的 action.yml。发布条件与令牌权限保持不变。

## 验收边界

本轮只核对清单、公开校验记录、代码引用和打包配置。未在本机安装依赖、运行测试或构建。锁文件依据上游发行元数据与公开锁记录整理，冻结安装和实际下载的完整性仍待验证。

后续 Actions 应验证 Web 冻结安装、路由对照、严格类型检查、静态渲染和会话隔离，执行 Go 模块校验、竞态检测、SQLite 与 PostgreSQL 19 迁移集成、发布包及镜像检查。amd64 容器检查与 arm64 架构检查分别记录。真实 NAS、浏览器和已有数据库升级均未执行。
