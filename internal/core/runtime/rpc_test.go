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
	if resource.Menu != "Account Usage" || resource.Description != pluginDescription {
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
		"Past cycles",
		"sumCycleUsage",
		"/cycles/refresh",
		"account.display_email",
		"account.display_plan",
		"plan-badge",
		"Email / plan",
		"Token usage",
		"Amount (USD)",
		"estimate-header",
		"Estimated quota (USD)",
		"Input ' + integer.format(usage.input_tokens || 0) + ' / Output '",
		"Cache ' + integer.format",
		"Currently used",
		"Estimated total quota",
		"cycle-account-refresh",
		"auth_id=" + "' + encodeURIComponent(authID)",
		"data-status=\"enabled\"",
		"data-status=\"disabled\"",
		"data-status=\"deleted\"",
		"Current cycle",
		"account-detail-view",
		"Back to accounts",
		"history.pushState",
		"Account details",
	} {
		if !strings.Contains(dashboard, expected) {
			t.Fatalf("dashboard missing %q", expected)
		}
	}
	for _, removed := range []string{"id=\"management-key\"", "id=\"connect\"", "id=\"cycles-table\"", "id=\"cycle-amount-header\"", "colspan=\"11\"", "<th>Provider / model</th>", "<th>Status</th>", "className = 'account-status'", "account-detail-row"} {
		if strings.Contains(dashboard, removed) {
			t.Fatalf("dashboard still contains %q", removed)
		}
	}
}
