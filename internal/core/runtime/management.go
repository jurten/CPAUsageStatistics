package runtime

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"
	"time"

	"github.com/onevent/cpa-usage-statistics/internal/core/web"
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
			{Method: http.MethodGet, Path: base + "/summary", Description: "查询统一账号用量视图、状态、Token 和 USD/CNY 等效成本。"},
			{Method: http.MethodGet, Path: base + "/cycles", Description: "查询统一账号视图中的当前周期和完整历史周期。"},
			{Method: http.MethodPost, Path: base + "/cycles/refresh", Description: "立即观测 Codex 额度并检测周期重置；可用 auth_id 只检测一个认证文件。"},
			{Method: http.MethodGet, Path: base + "/health", Description: "查询持久化和价格同步状态。"},
			{Method: http.MethodPost, Path: base + "/prices/sync", Description: "立即从配置的 HTTPS 来源同步模型价格。"},
		},
		Resources: []resourceRoute{
			{Path: "/dashboard", Menu: "账号用量", Description: pluginDescription},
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
			return jsonErrorResponse(http.StatusServiceUnavailable, "额度周期跟踪未启用")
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
			return jsonErrorResponse(http.StatusServiceUnavailable, "插件尚未初始化")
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
			return jsonErrorResponse(http.StatusServiceUnavailable, "价格管理器尚未初始化")
		}
		ctx, cancel := context.WithTimeout(context.Background(), time.Duration(cfg.Pricing.RequestTimeoutSeconds)*time.Second)
		defer cancel()
		if err := prices.sync(ctx); err != nil {
			return jsonErrorResponse(http.StatusBadGateway, err.Error())
		}
		return jsonResponse(http.StatusOK, prices.status())
	default:
		return jsonErrorResponse(http.StatusNotFound, "未找到插件路由")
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
		return jsonErrorResponse(http.StatusInternalServerError, "序列化响应失败")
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
