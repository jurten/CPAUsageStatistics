# 贡献指南

感谢你为 CPA Usage Statistics 提交改进。

## 开发环境

- Go 1.26+
- 支持 CGO 的 C 编译器
- `make`
- Docker（仅在交叉构建 Linux amd64/arm64 时需要）

## 本地验证

提交前请至少执行：

```bash
make test
make race
go vet ./...
make abi-smoke
```

修改仪表盘时，额外执行：

```bash
node --check <(sed -n '/<script>/,/<\/script>/p' internal/core/web/dashboard.html | sed '1d;$d')
make preview
```

## Pull Request

- 一个 Pull Request 聚焦一个问题或功能。
- 新行为需要相应测试；配置或安装方式变化需要同步更新 README。
- 不要提交 CPA Management Key、OAuth Token、认证文件、真实账号标识或用量数据库。
- 保持 `pluginID`、动态库文件名和 Release 资产前缀均为 `cpa-usage-statistics`。

## 发布

维护者先更新 `internal/core/contract/types.go` 中的 `PluginVersion`，再创建同版本标签，例如 `v0.5.3`。GitHub Actions 会构建商店要求的平台 ZIP 和 `checksums.txt`，并发布 GitHub Release。
