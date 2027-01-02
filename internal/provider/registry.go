package provider

import (
	"fmt"
	"net/http"
	"strings"

	"github.com/apollo-cli/apollo/internal/config"
)

// BuildFromConfig instantiates a Provider adapter by name from Apollo's config.
func BuildFromConfig(cfg config.Config, providerName string, client *http.Client) (Provider, error) {
	name := strings.TrimSpace(providerName)
	if name == "" {
		name = strings.TrimSpace(cfg.Provider)
	}
	if name == "" {
		return nil, fmt.Errorf("no provider configured")
	}

	pCfg, ok := cfg.Providers[name]
	if !ok {
		switch strings.ToLower(name) {
		case "openai":
			pCfg = config.Provider{Type: "openai", BaseURL: "https://api.openai.com/v1"}
		case "openrouter":
			pCfg = config.Provider{Type: "openai", BaseURL: "https://openrouter.ai/api/v1"}
		case "anthropic":
			pCfg = config.Provider{Type: "anthropic", BaseURL: "https://api.anthropic.com/v1"}
		case "ollama":
			pCfg = config.Provider{Type: "openai", BaseURL: "http://localhost:11434/v1"}
		default:
			return nil, fmt.Errorf("provider %q not found in configuration", name)
		}
	}

	family := strings.ToLower(strings.TrimSpace(pCfg.Type))
	if family == "" {
		if strings.Contains(strings.ToLower(name), "anthropic") || strings.Contains(strings.ToLower(pCfg.BaseURL), "anthropic") {
			family = "anthropic"
		} else {
			family = "openai"
		}
	}

	if client == nil {
		client = newHTTPClient(pCfg)
	}
	switch family {
	case "openai":
		return NewOpenAIProvider(name, pCfg.BaseURL, pCfg.APIKey, client), nil
	case "anthropic":
		return NewAnthropicProvider(name, pCfg.BaseURL, pCfg.APIKey, client), nil
	default:
		return nil, fmt.Errorf("unsupported provider type %q for %q", pCfg.Type, name)
	}
}
