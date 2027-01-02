package claudecodeadapter

import (
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

// RequestConfigFromRules builds the new effect engine's operator configuration
// (RequestConfig) from the production rules.json, so the
// operator's configuration reaches the engine the same way a golden-corpus
// row's rules_config does. Today it carries kube_contexts (per-context allow,
// abstain_other and allow_verbs) and the buildtools block (recipeRunners); a nil cfg yields the zero RequestConfig.
func RequestConfigFromRules(cfg *configrules.Config) RequestConfig {
	if cfg == nil {
		return RequestConfig{}
	}
	return RequestConfig{KubeContexts: cfg.KubeContextRules(), Buildtools: cfg.Buildtools}
}

// LoadRequestConfig reads rules.json from configrules.DefaultPath and returns
// RequestConfigFromRules of it.
func LoadRequestConfig() RequestConfig {
	return RequestConfigFromRules(configrules.Load(configrules.DefaultPath()))
}
