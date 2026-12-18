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
				return nil, fmt.Errorf("failed to parse plugin lifecycle request: %w", err)
			}
		}
		if request.SchemaVersion < 1 {
			return nil, fmt.Errorf("CPA plugin JSON schema version %d is not supported", request.SchemaVersion)
		}
		if err := globalRuntime.configure(request.ConfigYAML); err != nil {
			return nil, err
		}
		return marshalOK(pluginRegistration())
	case methodUsageHandle:
		var record usageRecord
		if err := json.Unmarshal(raw, &record); err != nil {
			return nil, fmt.Errorf("failed to parse usage record: %w", err)
		}
		globalRuntime.handleUsage(record)
		return marshalOK(struct{}{})
	case methodManagementRegister:
		var request managementRegistrationRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, fmt.Errorf("failed to parse management route registration request: %w", err)
		}
		return marshalOK(globalRuntime.registerManagement(request))
	case methodManagementHandle:
		var request managementRequest
		if err := json.Unmarshal(raw, &request); err != nil {
			return nil, fmt.Errorf("failed to parse management request: %w", err)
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
			Author:           "Oniokey",
			GitHubRepository: "https://github.com/jurten/CPAUsageStatistics",
			Logo:             "",
			ConfigFields: []configField{
				{Name: "data_file", Type: "string", Description: "BoltDB usage database path; relative paths are resolved from the CPA working directory."},
				{Name: "retention_days", Type: "integer", Description: "Days to keep per-request usage, 0–3650; 0 keeps it forever."},
				{Name: "queue_size", Type: "integer", Description: "Async write queue capacity, 128–1000000."},
				{Name: "flush_interval_seconds", Type: "integer", Description: "Batch flush interval in seconds, 1–60."},
				{Name: "include_non_generation", Type: "boolean", Description: "Whether to count generate=false token-counting requests."},
				{Name: "cycle_tracking_enabled", Type: "boolean", Description: "Whether to observe official Codex and Claude quota windows automatically and start a new cycle after a scheduled or early reset."},
				{Name: "quota_poll_interval_seconds", Type: "integer", Description: "Codex and Claude quota polling interval in seconds, 30–86400 (max 1 day); shorter intervals detect early resets more precisely."},
				{Name: "usd_to_cny", Type: "number", Description: "Fixed USD-to-CNY exchange rate; must be greater than 0."},
				{Name: "timezone", Type: "string", Description: "IANA time zone for reports, e.g. Asia/Shanghai."},
				{Name: "pricing", Type: "object", Description: "models.dev price sync, cache, timeout, and manual price override settings."},
				{Name: "provider_aliases", Type: "object", Description: "Extra mapping from CPA provider names to price catalog provider names."},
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
