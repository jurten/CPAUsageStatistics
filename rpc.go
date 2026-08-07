package main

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
				{Name: "data_file", Type: "string", Description: "BoltDB 持久化文件路径。"},
				{Name: "retention_days", Type: "integer", Description: "逐请求用量保留天数，0 表示永久保留。"},
				{Name: "usd_to_cny", Type: "number", Description: "美元换算人民币的固定汇率。"},
				{Name: "timezone", Type: "string", Description: "报表使用的 IANA 时区。"},
				{Name: "pricing", Type: "object", Description: "models.dev 同步、缓存及手工价格覆盖配置。"},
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
