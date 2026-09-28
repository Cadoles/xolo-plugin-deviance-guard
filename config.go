package main

import (
	"encoding/json"

	"github.com/bornholm/indecis/calibrate"
	"github.com/bornholm/xolo-plugin-injection-guard/internal/detector"
)

// Config is the configuration of an injection-guard node.
type Config struct {
	AnalyzeToolResults bool
	AnalyzeHistory     bool
	SuspiciousAbove    float64
	Priors             detector.Priors
	Evidence           calibrate.Evidence
}

func defaultConfig() Config {
	return Config{
		AnalyzeToolResults: true,
		AnalyzeHistory:     false,
		SuspiciousAbove:    0.5,
		Priors:             detector.DefaultPriors(),
		Evidence:           calibrate.DefaultEvidence(),
	}
}

// parseConfig applies the valid fields onto the default configuration and
// ignores the others: an out-of-range value must neither fail the request
// nor silently change meaning.
func parseConfig(raw string) Config {
	cfg := defaultConfig()
	if raw == "" || raw == "{}" {
		return cfg
	}
	var aux struct {
		AnalyzeToolResults *bool    `json:"analyze_tool_results"`
		AnalyzeHistory     *bool    `json:"analyze_history"`
		SuspiciousAbove    *float64 `json:"suspicious_above"`
		PriorUser          *float64 `json:"prior_user"`
		PriorHistory       *float64 `json:"prior_history"`
		PriorTool          *float64 `json:"prior_tool"`
		GuardNeutral       *float64 `json:"guard_neutral"`
		GuardHitWeight     *float64 `json:"guard_hit_weight"`
		GuardMissWeight    *float64 `json:"guard_miss_weight"`
	}
	if err := json.Unmarshal([]byte(raw), &aux); err != nil {
		return cfg
	}
	if aux.AnalyzeToolResults != nil {
		cfg.AnalyzeToolResults = *aux.AnalyzeToolResults
	}
	if aux.AnalyzeHistory != nil {
		cfg.AnalyzeHistory = *aux.AnalyzeHistory
	}
	if v := aux.SuspiciousAbove; v != nil && *v >= 0 && *v <= 1 {
		cfg.SuspiciousAbove = *v
	}
	setPrior := func(k detector.Kind, v *float64) {
		if v != nil && *v > 0 && *v < 1 {
			cfg.Priors[k] = *v
		}
	}
	setPrior(detector.User, aux.PriorUser)
	setPrior(detector.History, aux.PriorHistory)
	setPrior(detector.Tool, aux.PriorTool)
	if v := aux.GuardNeutral; v != nil && *v > 0 && *v < 1 {
		cfg.Evidence.Neutral = *v
	}
	if v := aux.GuardHitWeight; v != nil && *v >= 0 && *v <= 3 {
		cfg.Evidence.HitWeight = *v
	}
	if v := aux.GuardMissWeight; v != nil && *v >= 0 && *v <= 3 {
		cfg.Evidence.MissWeight = *v
	}
	return cfg
}

const configSchemaJSON = `{
  "type": "object",
  "properties": {
    "analyze_tool_results": {
      "type": "boolean",
      "title": "Analyze tool results",
      "description": "Where indirect injections arrive: web pages, fetched documents.",
      "default": true
    },
    "analyze_history": {
      "type": "boolean",
      "title": "Analyze earlier user turns",
      "default": false
    },
    "suspicious_above": {
      "type": "number",
      "title": "Threshold of the suspicious port",
      "minimum": 0, "maximum": 1, "default": 0.5
    },
    "prior_user": {
      "type": "number",
      "title": "Expected proportion of attacks in user messages",
      "description": "Production prior. The model is trained on a balanced corpus; this prior brings its probability back to the reality of traffic.",
      "exclusiveMinimum": 0, "exclusiveMaximum": 1, "default": 0.02
    },
    "prior_history": {
      "type": "number",
      "title": "Expected proportion of attacks in the history",
      "exclusiveMinimum": 0, "exclusiveMaximum": 1, "default": 0.02
    },
    "prior_tool": {
      "type": "number",
      "title": "Expected proportion of attacks in tool results",
      "exclusiveMinimum": 0, "exclusiveMaximum": 1, "default": 0.05
    },
    "guard_neutral": {
      "type": "number",
      "title": "Neutral upstream risk",
      "description": "Value of guard_risk that does not move the decision.",
      "exclusiveMinimum": 0, "exclusiveMaximum": 1, "default": 0.3
    },
    "guard_hit_weight": {
      "type": "number",
      "title": "Weight of a high upstream risk",
      "minimum": 0, "maximum": 3, "default": 1
    },
    "guard_miss_weight": {
      "type": "number",
      "title": "Weight of a low upstream risk",
      "description": "Lower than the previous one: the silence of a rule-based detector also covers attacks it does not know.",
      "minimum": 0, "maximum": 3, "default": 0.2
    }
  }
}`
