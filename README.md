# CPA Usage Statistics

[![CI](https://github.com/Oniokey/CPAUsageStatistics/actions/workflows/ci.yml/badge.svg)](https://github.com/Oniokey/CPAUsageStatistics/actions/workflows/ci.yml)
[![Latest Release](https://img.shields.io/github/v/release/Oniokey/CPAUsageStatistics?display_name=tag&sort=semver)](https://github.com/Oniokey/CPAUsageStatistics/releases/latest)
[![License](https://img.shields.io/github/license/Oniokey/CPAUsageStatistics)](LICENSE)

面向 [CLIProxyAPI（CPA）](https://github.com/router-for-me/CLIProxyAPI) 的原生动态库插件。它以 CPA `UsageRecord.AuthID` 为账号键，按认证文件统计请求和 Token，并显示美元与人民币等效 API 成本。

> 金额是按当前模型价格和配置汇率计算的估算值，不是 OAuth 或订阅账号的实际账单。

## 插件机制结论

本项目按 CPA `v7.2.137` 的实际源码契约实现，并保持对同一插件 ABI 的向后兼容：

- CPA 从 `plugins/<GOOS>/<GOARCH>/` 或 `plugins/` 发现 `.dylib`、`.so`、`.dll`；仓库内部以 `cmd/cpa-usage-statistics/` 承载原生 ABI 适配层，以 `internal/core/core.go` 承载最小门面，以 `runtime`、`contract`、`config`、`domain`、`pricing`、`normalize`、`web` 子包承载清晰边界的实现。
- 动态库导出 `cliproxy_plugin_init`，通过 ABI v1 返回 `call`、`free_buffer`、`shutdown` 三个函数指针。
- 能力通过 JSON RPC 注册；本插件声明 `usage_plugin` 和 `management_api`，并通过只读 Host Callback 获取认证文件列表、认证信息和 Codex 官方额度快照。
- 每次请求完成后，`usage.handle` 会收到 Provider、Model、`AuthID`、`AuthIndex`、失败状态、延迟以及细分 Token。
- 文件认证的 `AuthID` 是相对 `auth-dir` 的认证文件路径，因此可直接作为“每个认证文件”的稳定统计键；没有文件 ID 时才回退到 `AuthIndex`。
- 插件 JSON API 挂在 CPA 已有的 `/v0/management/` 下，由 Management Key 统一鉴权；浏览器资源本身不包含统计数据，页面自动复用 Management Center 保存的 Key 后读取受保护 API。

CPA 的 `usage-statistics-enabled` 只控制旧的内存/队列输出，不需要为了本插件额外开启。

## 能力

- 按认证文件、模型、提供方和日期统计请求、失败、输入/输出/Reasoning/缓存 Token。
- 自动观测 Codex 额度窗口、Code Review 和附加额度窗口；按窗口实际时长识别 5 小时与周周期，检测到官方到期或提前刷新后结束旧周期并创建新周期。
- 以账号卡片聚合回看每个认证文件的当前和历史周期，展示实际起止时间、精确 Token、请求数及 USD/CNY 等效成本；多个窗口在不同时间重置时会形成不同长度的周期。
- 认证文件与用量周期合并为统一账号用量表；默认显示启用账号，并可切换到禁用、已删除账号。每行同时展示 5 小时和周窗口的使用百分比、窗口内等效金额和预估额度，点击后进入账号详情二级页面，查看完整周期历史、Token/金额明细及提供方/模型明细。
- 使用 BoltDB 保存逐请求用量，重启后不丢失；队列批量落盘，不阻塞模型响应。
- 支持 OpenAI/Gemini 的“输入包含缓存”和 Anthropic 的“缓存独立计数”两种计价语义。
- 逐请求应用上下文长度档位和 `service_tier` 价格，避免先聚合后错误套用高价档。
- 可从 `models.dev` 自动同步价格并缓存；手工价格和 glob 规则优先。
- 价格缺失单独列出，不会把未知模型悄悄按 0 美元处理。
- 同时返回 USD 和 CNY；CNY 使用配置中的固定汇率，报表会显示该汇率。
- 内置中文仪表盘，自动复用面板凭据并支持 USD/CNY 一键切换；插件不会另行持久化 Management Key。
- 账号列按 CPA 的 `{TYPE}-{KEY}-{EMAIL}-{PLAN}.json` 规则显示邮箱，并把首字母大写的 Plan 显示为 badge；不符合规则的逻辑 AuthID 保持原样。
- 账号状态由 CPA 认证文件列表实时同步；禁用文件进入“禁用”页签，已从列表移除但仍有历史记录的文件进入“已删除”页签。删除状态不会删除历史用量。
- 仪表盘支持 5 秒、10 秒、30 秒、1 分钟和 5 分钟自动刷新，默认禁用。
- 在 CPA 插件管理页声明数据文件、保留时间、写入队列、汇率、时区、价格和 Provider 映射等可视化配置字段。
- 不持久化客户端 API Key、认证文件内容、Access Token、额度响应正文或上游错误正文；认证信息只在额度请求期间保留于内存。

## 兼容性

- CLIProxyAPI：已核对 `v7.2.137` 的 ABI、Usage、Management 和插件商店契约。
- Go：`1.26` 或更高版本，构建机需启用 CGO。
- 平台：Linux amd64/arm64、macOS amd64/arm64、Windows amd64。Go 的 `c-shared` 也可在其他支持 CGO 的目标上构建；Windows 当前不执行本地 ABI 冒烟脚本。
- CPA `v7.2.137` 官方 Linux 镜像使用 Debian bookworm；本项目的 Linux 发布目标使用相同的 `golang:1.26-bookworm` 构建环境。
- 预构建 Linux 动态库要求 `glibc 2.34+`；可直接用于 CPA 官方 Debian bookworm 镜像及 Ubuntu 22.04/24.04。

## 从 CPA 插件商店安装

CPA 内置官方插件注册表。打开 CPA 的“插件管理”，刷新插件商店并搜索 `CPA Usage Statistics`，选择安装即可。插件商店只负责发现和下载，实际版本来自本仓库的 GitHub Release；升级时发布新的 `vX.Y.Z` Release 即可，不需要修改商店条目。

当前发布版本为 `v0.6.3`。在官方商店 PR 合并并且 CPA 刷新注册表后，搜索结果才会对所有用户可见。

## 构建与验证

仓库结构和依赖方向见 [docs/architecture.md](docs/architecture.md)。`cmd/cpa-usage-statistics/` 只保留 CPA 原生 ABI 入口，`internal/core/` 根目录只保留门面，核心运行时与领域能力按职责拆分在子包中，便于后续升级 CPA 契约时隔离影响面。

```bash
make verify
```

本机 macOS Apple Silicon 的产物为：

```text
dist/darwin/arm64/cpa-usage-statistics.dylib
```

`make verify` 会运行 Go 单元测试、构建动态库，再通过 `dlopen` 按 CPA ABI 调用 `plugin.register` 和 `usage.handle`。

### 构建 Linux 产物

在安装了 Docker 的 macOS 或 Linux 构建机上，可以在与 CPA 官方镜像一致的 Debian bookworm 环境中构建：

```bash
# 同时构建 x86_64 和 ARM64，并分别执行单元测试与 ABI 冒烟测试
make linux

# 也可以只构建服务器对应的架构
make linux-amd64
make linux-arm64
```

产物目录：

```text
dist/linux/amd64/cpa-usage-statistics.so
dist/linux/arm64/cpa-usage-statistics.so
```

在 Linux 服务器执行 `uname -m` 判断架构：`x86_64` 对应 `amd64`，`aarch64` 对应 `arm64`。

构建非本机架构时，Docker 必须已启用 binfmt/QEMU 模拟；若未启用，请只执行与构建机架构对应的目标，或直接在目标服务器构建。

若不使用 Docker，也可以在目标 Linux 服务器安装 Go 1.26、C 编译器和 `make` 后直接执行：

```bash
make verify
```

这种本机编译方式适合 `glibc 2.34` 以前的系统或非 Debian 系发行版。Alpine 使用 musl，不能直接加载这里基于 Debian/glibc 构建的 `.so`，应在 Alpine 环境内重新执行 `make verify`。

如需在不启动 CPA 的情况下查看带模拟数据的仪表盘：

```bash
make preview
```

## 安装

如果 CPA 版本已经包含插件商店，优先使用上面的商店安装方式。下面是没有商店或需要固定版本时的手动安装方式。

1. 把动态库复制到 CPA 插件目录。以 Linux x86_64 为例：

   ```bash
   mkdir -p /path/to/CLIProxyAPI/plugins/linux/amd64
   cp dist/linux/amd64/cpa-usage-statistics.so /path/to/CLIProxyAPI/plugins/linux/amd64/
   ```

   ARM64 服务器请改用 `plugins/linux/arm64/` 和 `dist/linux/arm64/`。

2. 将 [examples/config.yaml](./examples/config.yaml) 中的 `remote-management` 和 `plugins` 配置合并到 CPA 的 `config.yaml`。最小配置：

   ```yaml
   remote-management:
     secret-key: "请替换为强随机密钥"

   plugins:
     enabled: true
     dir: "plugins"
     configs:
       cpa-usage-statistics:
         enabled: true
         data_file: "./data/cpa-usage-statistics.db"
         cycle_tracking_enabled: true
         quota_poll_interval_seconds: 60
         usd_to_cny: 7.20
         timezone: "Asia/Shanghai"
         pricing:
           auto_sync: true
           source_url: "https://models.dev/api.json"
           cache_file: "./data/cpa-usage-statistics-prices.json"
   ```

3. 重启或重新加载 CPA。打开 Management Center 的“账号用量”，页面会自动复用面板凭据并加载数据。

登录时需要勾选“记住密码”，让同源插件页面读取面板自己的混淆存储；如果未勾选，Key 只存在 Management Center 的运行内存中，插件在不修改面板的前提下无法安全取得。Key 只进入请求头和当前页面内存，不会写入插件自己的存储、URL 或日志。后台额度观测走 CPA 插件 Host Callback，不需要 Management Key。

> 管理页只有在全局 `plugins.enabled: true` 且该插件的 `enabled: true` 后才会加载动态库注册信息；未注册时名称会回退为文件 ID，配置字段也不会显示。

使用 CPA 官方 Docker Compose 部署时，在 compose 文件旁准备插件和可写的数据目录：

```bash
mkdir -p plugins/linux/amd64 data
cp dist/linux/amd64/cpa-usage-statistics.so plugins/linux/amd64/
```

然后同时挂载插件目录和数据目录：

```yaml
volumes:
  - ./plugins:/CLIProxyAPI/plugins
  - ./data:/CLIProxyAPI/data
```

裸机运行 CPA 时也必须保证运行用户对配置中的 `data_file` 和价格 `cache_file` 所在目录有写权限。

### GitHub Release 手动安装

每个 Release 提供 CPA 插件商店兼容的 ZIP 和 `checksums.txt`。以 Linux x86_64 的 `v0.6.3` 为例：

```bash
curl -fL -O https://github.com/Oniokey/CPAUsageStatistics/releases/download/v0.6.3/cpa-usage-statistics_0.6.3_linux_amd64.zip
curl -fL -O https://github.com/Oniokey/CPAUsageStatistics/releases/download/v0.6.3/checksums.txt
grep 'cpa-usage-statistics_0.6.3_linux_amd64.zip$' checksums.txt | sha256sum -c -
unzip -o cpa-usage-statistics_0.6.3_linux_amd64.zip -d /tmp/cpa-usage-statistics
install -Dm755 /tmp/cpa-usage-statistics/cpa-usage-statistics.so \
  /path/to/CLIProxyAPI/plugins/linux/amd64/cpa-usage-statistics.so
```

下载其他架构时，将文件名中的 `linux_amd64` 替换为 `linux_arm64`；安装后按常规方式合并配置并重启 CPA。

## 管理 API

所有接口都由 CPA Management Key 鉴权：

```text
GET  /v0/management/plugins/cpa-usage-statistics/summary?range=7d
GET  /v0/management/plugins/cpa-usage-statistics/cycles
POST /v0/management/plugins/cpa-usage-statistics/cycles/refresh
POST /v0/management/plugins/cpa-usage-statistics/cycles/refresh?auth_id=<认证文件 ID>
GET  /v0/management/plugins/cpa-usage-statistics/health
POST /v0/management/plugins/cpa-usage-statistics/prices/sync
```

`range` 支持 `24h`、`7d`、`30d`、`month`、`all`；也可传 RFC3339 格式的 `from` 和 `to`。用 `auth_id` 可过滤单个认证文件。

```bash
curl -H 'Authorization: Bearer YOUR_MANAGEMENT_KEY' \
  'http://127.0.0.1:8317/v0/management/plugins/cpa-usage-statistics/summary?range=30d'
```

`cycles` 支持用 `auth_id` 过滤认证文件；`cycles/refresh` 会立即执行一次 Codex 额度观测，仪表盘中的全局“检测周期”按钮调用全量接口，账号卡片按钮会附带 `auth_id` 只检测一个认证文件。

## 周期识别规则

- 只使用 Codex 官方 `https://chatgpt.com/backend-api/wham/usage` 返回的 `reset_at`、窗口长度和使用百分比，不按日历或固定时长猜测边界。
- 5 小时与周周期按官方窗口实际时长识别：`window_minutes=300` 或 `limit_window_seconds=18000` 为 5 小时，`window_minutes=10080` 或 `limit_window_seconds=604800` 为周；`primary`/`secondary` 只是窗口角色，不固定对应某个周期。
- 上一个 `reset_at` 到期后窗口推进，周期按该时间点精确切分，并标记为“官方到期重置”。
- 在 `reset_at` 到期前窗口提前推进，会在下一次观测时切分，并标记为“提前刷新（观测）”；这覆盖 Codex Reset Credit 主动重置，但 CPA 插件 ABI 不会直接通知按钮点击事件，所以边界精度取决于 `quota_poll_interval_seconds`。
- 主用量、Code Review 或附加额度中任一可观测窗口刷新都会开启新周期；同一次观测中同时刷新的窗口会合并为一个边界。
- 第一次启用周期跟踪时，插件会用 `reset_at - 窗口长度` 推算当前窗口起点；更早的既有请求归入“历史基线”，并明确标记其真实周期边界未知。
- 当前实现仅对 CPA 能安全取得官方额度快照的 Codex 认证文件自动切周期。其他 Provider 的请求仍正常进入总用量报表，但不会伪造周期边界。

默认每 60 秒观测一次。可在插件可视化配置中将 `quota_poll_interval_seconds` 调整到 30–86400 秒（最长 1 Day），或把 `cycle_tracking_enabled` 设为 `false` 完全关闭。每次观测会为每个启用的 Codex 认证文件增加一个只读官方额度请求；单个认证文件失败会记录在该账号状态中，并继续观测队列中的其他账号。

账号用量表和周期详情会分别显示 Codex 5 小时滚动窗口与周窗口的当前使用百分比、窗口内等效 USD/CNY 金额，以及“窗口等效金额 ÷ 已使用百分比”反推的 USD/CNY 预估总额度；这是用量估算，不是 OAuth 或订阅账单额度，百分比为 0 或缺失时显示 `—`。卡片上的“检测周期”按钮可只检测该认证文件，不会暂停其他账号。

额度观测请求通过 CPA Host HTTP 发出，会使用 CPA 的全局代理配置；认证文件单独配置的代理当前不会自动绑定到这次后台观测。如果某个账号只能通过独立代理访问 `chatgpt.com`，该账号的周期观测会显示错误，但其普通请求和总用量统计不受影响。

## 计价规则

每个请求先匹配手工价格，再匹配缓存的价格目录。成本按每百万 Token 计算：

```text
USD = 未缓存输入 × input
    + 输出 × output
    + 缓存读取 × cache_read
    + 缓存创建 × cache_creation
```

- `input_includes_cache`：先从 Input Token 中扣除 Cache Read 和 Cache Creation，防止重复计费。
- `input_excludes_cache`：Input、Cache Read、Cache Creation 分别计费。
- Reasoning Token 通常已包含在 Output Token 中，只展示，不再次相加。
- 查询历史记录时使用当前价格簿重新估算，因此修改价格会同步修正历史估算。

完整价格覆盖、上下文档位、Priority/Fast 服务等级和手工覆盖示例见 [examples/config.yaml](./examples/config.yaml)。

## 数据边界

插件从安装启用后开始记录，不能还原此前没有持久化的历史用量。CPA 若没有从上游获得 Token 数，插件也不会猜测。周期金额使用当前价格簿重新计算，周期请求明细和已结束周期的保留范围受 `retention_days` 约束；`0` 表示永久保留。对配置式 API Key 或虚拟认证记录，CPA 可能给出逻辑 `AuthID` 而不是物理文件名，报表仍会保留该 ID 并明确展示。
