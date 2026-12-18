package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/Oniokey/CPAUsageStatistics/internal/core/web"
)

var dashboardHTML = web.Dashboard()

func (r *pluginRuntime) registerManagement(request managementRegistrationRequest) managementRegistrationResponse {
	id := pluginIDFromResourceBase(request.ResourceBasePath)
	r.mu.Lock()
	r.activePluginID = id
	r.mu.Unlock()
	base := "/plugins/" + id
	return managementRegistrationResponse{
		Routes: []managementRoute{
			{Method: http.MethodGet, Path: base + "/summary", Description: "Get the unified account usage view, status, tokens, and equivalent USD/CNY cost."},
			{Method: http.MethodGet, Path: base + "/cycles", Description: "Get current and full historical cycles in the unified account view."},
			{Method: http.MethodPost, Path: base + "/cycles/refresh", Description: "Observe Codex and Claude quotas now and detect cycle resets; pass auth_id to check a single auth file."},
			{Method: http.MethodGet, Path: base + "/health", Description: "Get persistence and price sync status."},
			{Method: http.MethodPost, Path: base + "/prices/sync", Description: "Sync model prices now from the configured HTTPS source."},
		},
		Resources: []resourceRoute{
			{Path: "/dashboard", Menu: "Account Usage", Description: pluginDescription},
		},
	}
}

func (r *pluginRuntime) handleManagement(request managementRequest) managementResponse {
	path := strings.TrimRight(strings.TrimSpace(request.Path), "/")
	switch {
	case strings.HasSuffix(path, "/dashboard"):
		return managementResponse{
			StatusCode: http.StatusOK,
			Headers: http.Header{
				"Content-Type":            {"text/html; charset=utf-8"},
				"Cache-Control":           {"no-store"},
				"Content-Security-Policy": {"default-src 'none'; script-src 'unsafe-inline'; style-src 'unsafe-inline'; connect-src 'self'; img-src 'self' data:; base-uri 'none'; form-action 'none'; frame-ancestors 'self'"},
				"X-Content-Type-Options":  {"nosniff"},
				"Referrer-Policy":         {"no-referrer"},
			},
			Body: web.Dashboard(),
		}
	case strings.HasSuffix(path, "/summary") && strings.EqualFold(request.Method, http.MethodGet):
		cfg, store, prices, monitor := r.snapshot()
		if monitor != nil {
			_ = monitor.syncAuthStatuses(time.Now().UTC())
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		report, err := buildReport(ctx, request.Query, cfg, store, prices, monitor)
		if err != nil {
			return jsonErrorResponse(http.StatusBadRequest, err.Error())
		}
		return jsonResponse(http.StatusOK, report)
	case strings.HasSuffix(path, "/cycles/refresh") && strings.EqualFold(request.Method, http.MethodPost):
		_, _, _, monitor := r.snapshot()
		if monitor == nil || !monitor.snapshotStatus().Enabled {
			return jsonErrorResponse(http.StatusServiceUnavailable, "quota cycle tracking is not enabled")
		}
		authFilter := strings.TrimSpace(request.Query.Get("auth_id"))
		if err := monitor.poll(request.HostCallbackID, time.Now().UTC(), authFilter); err != nil {
			return jsonErrorResponse(http.StatusBadGateway, err.Error())
		}
		return jsonResponse(http.StatusOK, monitor.snapshotStatus())
	case strings.HasSuffix(path, "/cycles") && strings.EqualFold(request.Method, http.MethodGet):
		cfg, store, prices, monitor := r.snapshot()
		if monitor != nil {
			_ = monitor.syncAuthStatuses(time.Now().UTC())
		}
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		report, err := buildCycleReport(ctx, request.Query, cfg, store, prices, monitor)
		if err != nil {
			return jsonErrorResponse(http.StatusBadRequest, err.Error())
		}
		return jsonResponse(http.StatusOK, report)
	case strings.HasSuffix(path, "/health") && strings.EqualFold(request.Method, http.MethodGet):
		cfg, store, prices, monitor := r.snapshot()
		if store == nil || prices == nil {
			return jsonErrorResponse(http.StatusServiceUnavailable, "plugin is not initialized yet")
		}
		return jsonResponse(http.StatusOK, map[string]any{
			"plugin":    map[string]any{"id": r.currentPluginID(), "version": pluginVersion},
			"store":     store.status(),
			"pricing":   prices.status(),
			"cycles":    monitor.snapshotStatus(),
			"reporting": map[string]any{"timezone": cfg.Timezone, "usd_to_cny": cfg.USDToCNY, "retention_days": cfg.RetentionDays},
		})
	case strings.HasSuffix(path, "/prices/sync") && strings.EqualFold(request.Method, http.MethodPost):
		cfg, _, prices, _ := r.snapshot()
		if prices == nil {
			return jsonErrorResponse(http.StatusServiceUnavailable, "price manager is not initialized yet")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Pricing.RequestTimeoutSeconds)*time.Second)
		defer cancel()
		if err := prices.sync(ctx); err != nil {
			return jsonErrorResponse(http.StatusBadGateway, err.Error())
		}
		return jsonResponse(http.StatusOK, prices.status())
	default:
		return jsonErrorResponse(http.StatusNotFound, "plugin route not found")
	}
}

func (r *pluginRuntime) currentPluginID() string {
	r.mu.RLock()
	defer r.mu.RUnlock()
	if strings.TrimSpace(r.activePluginID) == "" {
		return pluginID
	}
	return r.activePluginID
}

func jsonResponse(status int, value any) managementResponse {
	body, err := json.Marshal(value)
	if err != nil {
		return jsonErrorResponse(http.StatusInternalServerError, "failed to serialize response")
	}
	return managementResponse{
		StatusCode: status,
		Headers: http.Header{
			"Content-Type":           {"application/json; charset=utf-8"},
			"Cache-Control":          {"no-store"},
			"X-Content-Type-Options": {"nosniff"},
		},
		Body: body,
	}
}

func jsonErrorResponse(status int, message string) managementResponse {
	body, _ := json.Marshal(map[string]any{
		"error": map[string]any{"status": status, "message": message},
	})
	return managementResponse{
		StatusCode: status,
		Headers: http.Header{
			"Content-Type":           {"application/json; charset=utf-8"},
			"Cache-Control":          {"no-store"},
			"X-Content-Type-Options": {"nosniff"},
		},
		Body: body,
	}
}
