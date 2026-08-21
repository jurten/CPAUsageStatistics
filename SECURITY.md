# 安全策略

## 支持范围

安全修复发布在最新版本；旧版本不保证单独回补。

## 报告漏洞

请通过本 GitHub 仓库的 Security 页面提交 Private vulnerability report。不要在公开 Issue 中发布 Management Key、OAuth Token、认证文件、账号标识、数据库内容或可复现的敏感请求。

报告中请包含受影响版本、部署平台、影响说明和最小复现步骤。维护者确认后会协调修复和披露时间。

## 数据安全边界

本插件会持久化 CPA 提供的用量元数据，但不应持久化认证文件内容、Access Token、客户端 API Key 或 Management Key。额度观测期间读取的认证信息仅在进程内存中用于官方只读请求。
