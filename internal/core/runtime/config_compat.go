package runtime

import (
	configpkg "github.com/onevent/cpa-usage-statistics/internal/core/config"
)

type pluginConfig = configpkg.Config

func defaultConfig() pluginConfig                  { return configpkg.Default() }
func parseConfig(raw []byte) (pluginConfig, error) { return configpkg.Parse(raw) }

func defaultProviderAliases() map[string]string {
	return map[string]string{
		"codex": "openai", "openai": "openai", "claude": "anthropic", "anthropic": "anthropic",
		"gemini": "google", "antigravity": "google", "aistudio": "google", "google": "google",
		"vertex": "google-vertex", "xai": "xai", "grok": "xai", "kimi": "moonshotai", "moonshot": "moonshotai",
		"deepseek": "deepseek", "zhipu": "zhipuai", "zhipuai": "zhipuai", "glm": "zhipuai",
		"minimax": "minimax", "openai-compatible": "",
	}
}
