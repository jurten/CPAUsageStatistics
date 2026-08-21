package runtime

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestRegistrationDeclaresUsageAndManagementCapabilities(t *testing.T) {
	raw, err := marshalOK(pluginRegistration())
	if err != nil {
		t.Fatal(err)
	}
	var outer struct {
		OK     bool            `json:"ok"`
		Result json.RawMessage `json:"result"`
	}
	if err = json.Unmarshal(raw, &outer); err != nil {
		t.Fatal(err)
	}
	if !outer.OK {
		t.Fatal("registration envelope is not ok")
	}
	var result map[string]any
	if err = json.Unmarshal(outer.Result, &result); err != nil {
		t.Fatal(err)
	}
	capabilities := result["capabilities"].(map[string]any)
	if capabilities["usage_plugin"] != true || capabilities["management_api"] != true {
		t.Fatalf("capabilities = %+v", capabilities)
	}

	metadata, ok := result["metadata"].(map[string]any)
	if !ok {
		t.Fatalf("metadata = %#v", result["metadata"])
	}
	if metadata["Name"] != "CPA Usage Statistics" {
		t.Fatalf("metadata Name = %#v", metadata["Name"])
	}
	if metadata["Version"] != pluginVersion || metadata["Author"] != "Oniokey" {
		t.Fatalf("metadata = %+v", metadata)
	}
	fields, ok := metadata["ConfigFields"].([]any)
	if !ok || len(fields) != 11 {
		t.Fatalf("config fields = %#v", metadata["ConfigFields"])
	}
	wantTypes := map[string]string{
		"data_file":                   "string",
		"retention_days":              "integer",
		"queue_size":                  "integer",
		"flush_interval_seconds":      "integer",
		"include_non_generation":      "boolean",
		"cycle_tracking_enabled":      "boolean",
		"quota_poll_interval_seconds": "integer",
		"usd_to_cny":                  "number",
		"timezone":                    "string",
		"pricing":                     "object",
		"provider_aliases":            "object",
	}
	for _, rawField := range fields {
		field, okField := rawField.(map[string]any)
		if !okField {
			t.Fatalf("config field = %#v", rawField)
		}
		name, _ := field["Name"].(string)
		fieldType, _ := field["Type"].(string)
		if wantTypes[name] != fieldType {
			t.Fatalf("config field %q type = %q", name, fieldType)
		}
		description, _ := field["Description"].(string)
		if strings.TrimSpace(description) == "" {
			t.Fatalf("config field %q has no description", name)
		}
		delete(wantTypes, name)
	}
	if len(wantTypes) != 0 {
		t.Fatalf("missing config fields = %+v", wantTypes)
	}
}

func TestPluginIDFromResourceBase(t *testing.T) {
	if got := pluginIDFromResourceBase("/v0/resource/plugins/custom-name"); got != "custom-name" {
		t.Fatalf("plugin id = %q", got)
	}
}

func TestManagementRegistrationDeclaresDashboardDescription(t *testing.T) {
	runtime := &pluginRuntime{}
	result := runtime.registerManagement(managementRegistrationRequest{
		ResourceBasePath: "/v0/resource/plugins/cpa-usage-statistics",
	})
	if len(result.Resources) != 1 {
		t.Fatalf("resources = %#v", result.Resources)
	}
	resource := result.Resources[0]
	if resource.Menu != "账号用量" || resource.Description != pluginDescription {
		t.Fatalf("resource = %#v", resource)
	}
}

func TestDashboardReusesPanelCredentialAndCompactsUsageColumns(t *testing.T) {
	dashboard := string(dashboardHTML)
	for _, expected := range []string{
		"localStorage.getItem('cli-proxy-auth')",
		"id=\"currency\"",
		"id=\"auto-refresh\"",
		"id=\"detect-cycles\"",
		"id=\"cycle-account\"",
		"id=\"cycles\"",
		"cycle-account-grid",
		"cycle-account-card",
		"cycle-history",
		"历史周期",
		"sumCycleUsage",
		"/cycles/refresh",
		"account.display_email",
		"account.display_plan",
		"plan-badge",
		"邮箱 / 套餐",
		"Token 用量",
		"金额（USD）",
		"estimate-header",
		"预估额度（USD）",
		"输入 ' + integer.format(usage.input_tokens || 0) + ' / 输出 '",
		"缓存 ' + integer.format",
		"当前已使用",
		"预估总额度",
		"cycle-account-refresh",
		"auth_id=" + "' + encodeURIComponent(authID)",
		"data-status=\"enabled\"",
		"data-status=\"disabled\"",
		"data-status=\"deleted\"",
		"当前周期",
		"account-detail-view",
		"返回账号列表",
		"history.pushState",
		"账号详情",
	} {
		if !strings.Contains(dashboard, expected) {
			t.Fatalf("dashboard missing %q", expected)
		}
	}
	for _, removed := range []string{"id=\"management-key\"", "id=\"connect\"", "id=\"cycles-table\"", "id=\"cycle-amount-header\"", "colspan=\"11\"", "<th>提供方 / 模型</th>", "<th>状态</th>", "className = 'account-status'", "account-detail-row"} {
		if strings.Contains(dashboard, removed) {
			t.Fatalf("dashboard still contains %q", removed)
		}
	}
}
