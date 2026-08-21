package runtime

import (
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
)

const (
	methodPluginRegister     = "plugin.register"
	methodPluginReconfigure  = "plugin.reconfigure"
	methodUsageHandle        = "usage.handle"
	methodManagementRegister = "management.register"
	methodManagementHandle   = "management.handle"
)

func dispatch(method string, raw []byte) ([]byte, error) {
	switch method {
	case methodPluginRegister, methodPluginReconfigure:
		var request lifecycleRequest
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &request); err != nil {
				return nil, fmt.Errorf("解析插件生命周期请求失败: %w", err)
			}
		}
		if request.SchemaVersion < 1 {
			return nil, fmt.Errorf("CPA 插件 JSON schema 版本 %d 不受支持", request.SchemaVersion)
		}
		if err := globalRuntime.configure(request.ConfigYAML); err != nil {
			return nil, err
		}
		return marshalOK(pluginRegistration())
	case methodUsageHandle:
		var record usageRecord
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, fmt.Errorf("解析用量记录失败: %w", err)
		}
		globalRuntime.handleUsage(record)
		return marshalOK(struct{}{})
	case methodManagementRegister:
		var request managementRegistrationRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, fmt.Errorf("解析管理路由注册请求失败: %w", err)
		}
		return marshalOK(globalRuntime.registerManagement(request))
	case methodManagementHandle:
		var request managementRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, fmt.Errorf("解析管理请求失败: %w", err)
		}
		return marshalOK(globalRuntime.handleManagement(request))
	default:
		return marshalError("unknown_method", "unknown method: "+method, http.StatusNotFound), nil
	}
}

// Dispatch routes one CPA JSON-RPC request to the plugin runtime.
func Dispatch(method string, raw []byte) ([]byte, error) {
	return dispatch(method, raw)
}

// MarshalError builds a CPA error envelope for the native ABI adapter.
func MarshalError(code, message string, status int) []byte {
	return marshalError(code, message, status)
}

func pluginRegistration() registration {
	return registration{
		SchemaVersion: schemaVersion,
		Metadata: pluginMetadata{
			Name:             pluginName,
			Version:          pluginVersion,
			Author:           "onevent",
			GitHubRepository: "https://github.com/onevent/CPAUsageStatistics",
			Logo:             "",
			ConfigFields: []configField{
				{Name: "data_file", Type: "string", Description: "BoltDB 用量数据库路径；相对路径以 CPA 工作目录为基准。"},
				{Name: "retention_days", Type: "integer", Description: "逐请求用量保留天数，范围 0–3650；0 表示永久保留。"},
				{Name: "queue_size", Type: "integer", Description: "异步写入队列容量，范围 128–1000000。"},
				{Name: "flush_interval_seconds", Type: "integer", Description: "批量落盘间隔秒数，范围 1–60。"},
				{Name: "include_non_generation", Type: "boolean", Description: "是否统计 generate=false 的 Token 计数类请求。"},
				{Name: "cycle_tracking_enabled", Type: "boolean", Description: "是否自动观测 Codex 官方额度窗口，并在官方或提前重置后开启新统计周期。"},
				{Name: "quota_poll_interval_seconds", Type: "integer", Description: "Codex 额度观测间隔秒数，范围 30–86400（最长 1 Day）；越短越接近主动重置时刻。"},
				{Name: "usd_to_cny", Type: "number", Description: "美元换算人民币的固定汇率，必须大于 0。"},
				{Name: "timezone", Type: "string", Description: "报表使用的 IANA 时区，例如 Asia/Shanghai。"},
				{Name: "pricing", Type: "object", Description: "models.dev 价格同步、缓存、超时及手工价格覆盖配置。"},
				{Name: "provider_aliases", Type: "object", Description: "CPA Provider 名到价格目录 Provider 名的附加映射。"},
			},
		},
		Capabilities: registrationCapabilities{
			UsagePlugin:   true,
			ManagementAPI: true,
		},
	}
}

func pluginIDFromResourceBase(path string) string {
	path = strings.Trim(strings.TrimSpace(path), "/")
	if path == "" {
		return pluginID
	}
	parts := strings.Split(path, "/")
	if len(parts) == 0 || strings.TrimSpace(parts[len(parts)-1]) == "" {
		return pluginID
	}
	return parts[len(parts)-1]
}
