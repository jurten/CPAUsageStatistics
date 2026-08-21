# 项目结构

仓库按“可执行入口、核心实现、运维资源、文档”分层，动态库仍然由
`cmd/cpa-usage-statistics` 构建，避免改变 CPA 的插件 ABI 和文件名。

```text
.
├── cmd/
│   ├── cpa-usage-statistics/  # c-shared 动态库入口与 CPA ABI 适配
│   └── preview/               # 本地模拟数据仪表盘预览服务
├── internal/core/             # 插件业务核心及同包单元测试
│   └── web/dashboard.html     # 嵌入 CPA Management Center 的仪表盘
├── examples/config.yaml       # CPA 配置合并示例
├── scripts/                   # ABI 冒烟、Release 打包和发行包校验
├── store/                     # CPA 官方插件商店 Registry 收录条目
├── docs/                      # 架构与维护文档
└── .github/workflows/         # CI 与跨平台 Release 自动化
```

## 依赖方向

- `cmd/cpa-usage-statistics` 只负责 C ABI、内存回调和 Host Callback 适配，依赖 `internal/core`。
- `internal/core` 不依赖 `cmd`，集中处理配置、用量存储、价格、额度周期、管理 API 和仪表盘资源。
- `cmd/preview` 只读取 `internal/core/web/dashboard.html`，返回模拟数据，不启动真实插件运行时。
- `scripts` 通过 `go build ./cmd/cpa-usage-statistics` 生成 CPA 所需动态库，不参与运行时包依赖。

## 修改与发布边界

- 修改统计、计价、周期或管理接口时，优先在 `internal/core` 增加实现和测试。
- 修改 ABI 或 CPA Host Callback 时，只触碰 `cmd/cpa-usage-statistics` 与对应的核心适配接口，并运行 `make abi-smoke`。
- 修改仪表盘时同步更新 `internal/core/web/dashboard.html` 的 JavaScript 语法检查和预览服务。
- 发布版本只更新 `internal/core/types.go` 的 `pluginVersion`、变更日志（如有）和 Git tag；Release workflow 会生成商店要求的 ZIP 与 `checksums.txt`。
