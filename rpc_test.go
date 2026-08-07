package main

import (
	"encoding/json"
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
}

func TestPluginIDFromResourceBase(t *testing.T) {
	if got := pluginIDFromResourceBase("/v0/resource/plugins/custom-name"); got != "custom-name" {
		t.Fatalf("plugin id = %q", got)
	}
}
