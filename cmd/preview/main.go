package main

import (
	"bytes"
	"encoding/json"
	"flag"
	"log"
	"net/http"
	"os"
	"time"
)

func main() {
	address := flag.String("addr", "127.0.0.1:8766", "preview server address")
	flag.Parse()
	dashboard, err := os.ReadFile("web/dashboard.html")
	if err != nil {
		log.Fatal(err)
	}
	dashboard = bytes.Replace(dashboard, []byte("let managementKey = '';"), []byte("let managementKey = 'preview';"), 1)
	mux := http.NewServeMux()
	mux.HandleFunc("/web/dashboard.html", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = writer.Write(dashboard)
	})
	mux.HandleFunc("/v0/management/plugins/cpa-usage-statistics/summary", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(sampleReport())
	})
	mux.HandleFunc("/v0/management/plugins/cpa-usage-statistics/cycles", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(sampleCycles())
	})
	mux.HandleFunc("/v0/management/plugins/cpa-usage-statistics/cycles/refresh", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(map[string]any{"enabled": true, "accounts_observed": 1, "last_success_at": time.Now().UTC()})
	})
	mux.HandleFunc("/v0/management/plugins/cpa-usage-statistics/prices/sync", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_, _ = writer.Write([]byte(`{"catalog_entries":3280}`))
	})
	log.Printf("preview: http://%s/web/dashboard.html", *address)
	log.Fatal(http.ListenAndServe(*address, mux))
}

func sampleCycles() map[string]any {
	now := time.Now().UTC()
	authID := "codex-2f4ea6e8-geralddunno1058@outlook.de-plus.json"
	usage := func(requests, input, output, cache int64, usd float64) map[string]any {
		return map[string]any{
			"requests": requests, "input_tokens": input, "output_tokens": output, "cache_read_tokens": cache,
			"total_tokens": input + output, "total_usd": usd, "total_cny": usd * 7.2, "price_coverage": 1.0,
		}
	}
	return map[string]any{
		"generated_at": now,
		"currency":     map[string]any{"usd_to_cny": 7.2, "usd": "USD", "cny": "CNY"},
		"timezone":     "Asia/Shanghai",
		"monitor": map[string]any{
			"enabled": true, "provider": "codex", "poll_interval_seconds": 60,
			"last_poll_at": now.Add(-20 * time.Second), "last_success_at": now.Add(-20 * time.Second), "accounts_observed": 1,
		},
		"accounts": []any{
			map[string]any{
				"auth_id": authID, "auth_name": authID, "display_email": "geralddunno1058@outlook.de", "display_plan": "Plus", "provider": "codex",
				"cycles": []any{
					map[string]any{"id": "active", "started_at": now.Add(-85 * time.Minute), "duration_seconds": 5100, "started_by": "early_reset_observed", "status": "active", "usage": usage(37, 28_450_312, 2_801_995, 19_403_102, 58.2741)},
					map[string]any{"id": "closed", "started_at": now.Add(-6 * time.Hour), "ended_at": now.Add(-85 * time.Minute), "duration_seconds": 17_700, "started_by": "initial_observation", "ended_by": "early_reset_observed", "status": "closed", "usage": usage(89, 63_120_445, 6_108_772, 45_203_114, 124.0368)},
				},
			},
		},
	}
}

func sampleReport() map[string]any {
	return map[string]any{
		"generated_at":       time.Now().UTC(),
		"range":              map[string]any{"name": "7d"},
		"currency":           map[string]any{"usd_to_cny": 7.2, "usd": "USD", "cny": "CNY"},
		"billing_disclaimer": "金额是按当前模型价格与固定汇率计算的等效 API 成本估算，不代表 OAuth/订阅账号的实际账单。",
		"totals": map[string]any{
			"requests": 284, "failed_requests": 7, "priced_requests": 281, "unpriced_requests": 3,
			"input_tokens": 186_400_000, "output_tokens": 17_800_000, "total_tokens": 204_200_000,
			"price_coverage": 0.992, "input_usd": 178.42, "output_usd": 201.11, "total_usd": 379.53, "total_cny": 2732.62,
		},
		"accounts": []any{
			map[string]any{"auth_id": "codex-2f4ea6e8-geralddunno1058@outlook.de-plus.json", "display_email": "geralddunno1058@outlook.de", "display_plan": "Plus", "providers": []string{"codex"}, "models": []string{"gpt-5.6", "gpt-5.6-terra"}, "usage": map[string]any{"requests": 126, "failed_requests": 2, "input_tokens": 92_000_000, "output_tokens": 9_100_000, "cache_read_tokens": 68_000_000, "total_tokens": 101_100_000, "total_usd": 182.31, "total_cny": 1312.63, "price_coverage": 1.0}},
			map[string]any{"auth_id": "claude-a1b2c3d4-design@example.com-pro.json", "display_email": "design@example.com", "display_plan": "Pro", "providers": []string{"claude"}, "models": []string{"claude-sonnet-5"}, "usage": map[string]any{"requests": 91, "failed_requests": 1, "input_tokens": 58_300_000, "output_tokens": 5_700_000, "cache_read_tokens": 43_000_000, "total_tokens": 64_000_000, "total_usd": 121.47, "total_cny": 874.58, "price_coverage": 1.0}},
			map[string]any{"auth_id": "gemini-c3d4e5f6-backup@example.com-free.json", "display_email": "backup@example.com", "display_plan": "Free", "providers": []string{"gemini"}, "models": []string{"gemini-3.5-flash", "private-preview"}, "usage": map[string]any{"requests": 67, "failed_requests": 4, "input_tokens": 36_100_000, "output_tokens": 3_000_000, "cache_read_tokens": 10_500_000, "total_tokens": 39_100_000, "total_usd": 75.75, "total_cny": 545.40, "price_coverage": 0.958}},
		},
		"series": []any{
			map[string]any{"date": "2026-08-01", "requests": 34, "tokens": 25_000_000, "usd": 42.10, "cny": 303.12},
			map[string]any{"date": "2026-08-02", "requests": 29, "tokens": 19_000_000, "usd": 36.80, "cny": 264.96},
			map[string]any{"date": "2026-08-03", "requests": 51, "tokens": 40_000_000, "usd": 71.25, "cny": 513.00},
			map[string]any{"date": "2026-08-04", "requests": 46, "tokens": 31_000_000, "usd": 54.30, "cny": 390.96},
			map[string]any{"date": "2026-08-05", "requests": 38, "tokens": 28_000_000, "usd": 47.60, "cny": 342.72},
			map[string]any{"date": "2026-08-06", "requests": 44, "tokens": 35_000_000, "usd": 64.18, "cny": 462.10},
			map[string]any{"date": "2026-08-07", "requests": 42, "tokens": 26_200_000, "usd": 63.30, "cny": 455.76},
		},
		"missing_prices": []any{
			map[string]any{"provider": "gemini", "model": "private-preview", "requests": 3, "tokens": 1_640_000},
		},
		"pricing": map[string]any{"auto_sync": true, "catalog_entries": 3280, "manual_entries": 1, "last_sync_at": time.Now().Add(-2 * time.Hour).UTC()},
	}
}
