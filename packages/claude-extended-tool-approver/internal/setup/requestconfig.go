package setup

import (
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/claudecodeadapter"
	"github.com/phillipgreenii/claude-extended-tool-approver/internal/rules/configrules"
)

// RequestConfigFromRules builds the new effect engine's operator configuration
// (claudecodeadapter.RequestConfig) from the production rules.json, so the
// operator's configuration reaches the engine the same way a golden-corpus
// row's rules_config does. Today it carries kube_contexts (per-context allow,
// abstain_other and allow_verbs); a nil cfg yields the zero RequestConfig.
func RequestConfigFromRules(cfg *configrules.Config) claudecodeadapter.RequestConfig {
	if cfg == nil {
		return claudecodeadapter.RequestConfig{}
	}
	return claudecodeadapter.RequestConfig{KubeContexts: cfg.KubeContextRules()}
}

// LoadRequestConfig reads rules.json from configrules.DefaultPath and returns
// RequestConfigFromRules of it.
func LoadRequestConfig() claudecodeadapter.RequestConfig {
	return RequestConfigFromRules(configrules.Load(configrules.DefaultPath()))
}
