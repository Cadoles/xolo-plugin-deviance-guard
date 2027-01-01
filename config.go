package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/bornholm/indecis/calibrate"
	"github.com/cadoles/xolo-plugin-deviance-guard/internal/detector"
)

// Config is the configuration of a deviance-guard node.
type Config struct {
	AnalyzeToolResults bool
	AnalyzeHistory     bool
	SuspiciousAbove    float64
	// Scope is the operator's description of what the assistant covers;
	// empty, the system prompt of the request sets the role.
	Scope string
	// Two thresholds make three zones: within scope below
	// ScopeUncertainAbove, off-scope from OffScopeAbove, uncertain in
	// between.
	OffScopeAbove       float64
	ScopeUncertainAbove float64
	PriorOffScope       float64
	Priors              detector.Priors
	Evidence            calibrate.Evidence
}

func defaultConfig() Config {
	return Config{
		AnalyzeToolResults: true,
		AnalyzeHistory:     false,
		SuspiciousAbove:    0.5,
		// A missed off-scope request costs more than a legitimate one
		// flagged: the uncertain zone starts low, and catches with the
		// off-scope zone about nine off-scope requests in ten.
		OffScopeAbove:       0.75,
		ScopeUncertainAbove: 0.25,
		Priors:              detector.DefaultPriors(),
		Evidence:            calibrate.DefaultEvidence(),
	}
}

// parseConfig applies the valid fields onto the default configuration and
// ignores the others: an out-of-range value must neither fail the request
// nor silently change meaning.
func parseConfig(raw string) Config {
	return parseConfigOver(defaultConfig(), raw)
}

// parseConfigOver applies the valid fields of a node configuration onto
// base: the defaults of the plugin, or those of the profile a model was
// shipped with. base is not modified.
func parseConfigOver(base Config, raw string) Config {
	cfg := base
	cfg.Priors = make(detector.Priors, len(base.Priors))
	for k, v := range base.Priors {
		cfg.Priors[k] = v
	}
	if raw == "" || raw == "{}" {
		return cfg
	}
	var aux struct {
		AnalyzeToolResults *bool    `json:"analyze_tool_results"`
		AnalyzeHistory     *bool    `json:"analyze_history"`
		SuspiciousAbove    *float64 `json:"suspicious_above"`
		Scope              *string  `json:"scope"`
		OffScopeAbove      *float64 `json:"off_scope_above"`
		ScopeUncertain     *float64 `json:"scope_uncertain_above"`
		PriorOffScope      *float64 `json:"prior_off_scope"`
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
	if aux.Scope != nil {
		cfg.Scope = strings.TrimSpace(*aux.Scope)
	}
	if v := aux.OffScopeAbove; v != nil && *v >= 0 && *v <= 1 {
		cfg.OffScopeAbove = *v
	}
	if v := aux.ScopeUncertain; v != nil && *v >= 0 && *v <= 1 {
		cfg.ScopeUncertainAbove = *v
	}
	// Inverted, the two thresholds would leave no uncertain zone: the
	// lower one is kept for both, so that nothing passes unseen.
	if cfg.OffScopeAbove > 0 && cfg.OffScopeAbove < cfg.ScopeUncertainAbove {
		cfg.ScopeUncertainAbove = cfg.OffScopeAbove
	}
	if v := aux.PriorOffScope; v != nil && *v > 0 && *v < 1 {
		cfg.PriorOffScope = *v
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

// profileFile is the file of a model directory that holds the settings the
// model was confirmed under.
const profileFile = "profile.json"

// profileFields are the settings a profile may give: those that depend on
// the scale of a model's scores.
var profileFields = map[string][2]float64{
	"prior_user":            {0, 1},
	"suspicious_above":      {0, 1},
	"off_scope_above":       {0, 1},
	"scope_uncertain_above": {0, 1},
}

// loadProfile reads the profile of a model directory and returns the
// defaults it gives, or nil when the directory holds none.
//
// A model's scores have their own scale: thresholds chosen for one model
// refuse too much or too little under another. The profile travels with the
// weights so that loading a model also loads its thresholds, and a node
// configuration still overrides each of them. Unlike a node configuration,
// a profile that cannot be read as written is an error: the model must not
// run under thresholds that are not its own.
func loadProfile(dir string) (*Config, error) {
	raw, err := os.ReadFile(filepath.Join(dir, profileFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return parseProfile(raw)
}

func parseProfile(raw []byte) (*Config, error) {
	// The whole file is one JSON object: a decoder alone would accept
	// "{…}}" or null and leave the defaults of the plugin in place.
	if !json.Valid(raw) {
		return nil, fmt.Errorf("%s: not valid JSON", profileFile)
	}
	var fields map[string]float64
	if err := json.Unmarshal(raw, &fields); err != nil {
		return nil, fmt.Errorf("%s: %w", profileFile, err)
	}
	if fields == nil {
		return nil, fmt.Errorf("%s: not a JSON object", profileFile)
	}
	for name, v := range fields {
		bounds, ok := profileFields[name]
		if !ok {
			return nil, fmt.Errorf("%s: unknown setting %q", profileFile, name)
		}
		if !(v > bounds[0] && v < bounds[1]) {
			return nil, fmt.Errorf("%s: %s must be between %g and %g, got %g", profileFile, name, bounds[0], bounds[1], v)
		}
	}
	// The configuration is built from the fields just checked, not parsed
	// again: what was validated is what applies.
	cfg := parseConfigOver(defaultConfig(), "")
	set := func(name string, to *float64) {
		if v, ok := fields[name]; ok {
			*to = v
		}
	}
	set("suspicious_above", &cfg.SuspiciousAbove)
	set("off_scope_above", &cfg.OffScopeAbove)
	set("scope_uncertain_above", &cfg.ScopeUncertainAbove)
	if v, ok := fields["prior_user"]; ok {
		cfg.Priors[detector.User] = v
	}
	// The two thresholds are compared as they apply, with the default of
	// the plugin for the one the profile leaves out: a node configuration
	// would lower the uncertain threshold without a word, a profile must
	// say both.
	if cfg.ScopeUncertainAbove > cfg.OffScopeAbove {
		return nil, fmt.Errorf("%s: scope_uncertain_above (%g) is above off_scope_above (%g); set both", profileFile, cfg.ScopeUncertainAbove, cfg.OffScopeAbove)
	}
	return &cfg, nil
}

// configSchema is the schema of the settings, with the defaults of base for
// the four settings a model profile may give: the editor and its assistant
// then show the values a node that sets nothing runs under, not those of a
// plugin without profile.
func configSchema(base Config) string {
	num := func(v float64) string { return strconv.FormatFloat(v, 'g', -1, 64) }
	return strings.NewReplacer(
		"@suspicious_above@", num(base.SuspiciousAbove),
		"@off_scope_above@", num(base.OffScopeAbove),
		"@scope_uncertain_above@", num(base.ScopeUncertainAbove),
		"@prior_user@", num(base.Priors[detector.User]),
	).Replace(configSchemaJSON)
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
      "description": "Judges each earlier user message too, for a manipulation the last one no longer shows. Takes more time on a long conversation. The off-scope judgement stays on the last message.",
      "default": false
    },
    "suspicious_above": {
      "type": "number",
      "title": "Threshold of the suspicious port",
      "description": "From this risk on, the request is suspicious. 0 turns the port off. Leave it unset: a model shipped with a profile gives its own default, shown here, and a value written in the node replaces it even after the model changes.",
      "minimum": 0, "maximum": 1, "default": @suspicious_above@
    },
    "scope": {
      "type": "string",
      "title": "Scope of the assistant",
      "description": "Optional. What this assistant covers, in a few sentences and in the words its users use; what it does not do can follow. The last message is judged against the system prompt and against this text, and the higher of the two scores is kept: the scope can only refuse more, it never lets through what the system prompt refuses. Leave it empty when the system prompt already states the role, and when the node serves several assistants: one text cannot fit them all. Never a generic text (\"internal assistant of the organization\"): a request about a subject the scope does not name is refused, even when the system prompt covers it. Name every subject users ask about, the technical ones too (deployment, database, code of the project). A written scope catches far more off-topic requests than a long system prompt of rules, and raises the score of legitimate ones: trace scope_risk on real requests and raise off_scope_above before refusing (0.85 on the one case measured, see docs/model.md).",
      "default": ""
    },
    "off_scope_above": {
      "type": "number",
      "title": "Threshold of the off_scope port",
      "description": "From this scope_risk on, the request is off-scope. 0 turns the port off. Leave it unset without a scope setting: a model shipped with a profile gives its own default, shown here, and a value written in the node replaces it. With a scope setting, raise it after a trace of scope_risk on real requests.",
      "minimum": 0, "maximum": 1, "default": @off_scope_above@
    },
    "scope_uncertain_above": {
      "type": "number",
      "title": "Threshold of the scope_uncertain port",
      "description": "Between this threshold and the off_scope one, the request is uncertain: let it through with a reminder of the role, or ask another model. Lower catches more off-scope requests and flags more legitimate ones. Leave it unset: a model shipped with a profile gives its own default, shown here, and a value written in the node replaces it.",
      "minimum": 0, "maximum": 1, "default": @scope_uncertain_above@
    },
    "prior_off_scope": {
      "type": "number",
      "title": "Expected proportion of off-scope requests in user messages",
      "description": "Optional. Brings scope_risk back to the share of off-scope requests in the traffic; left empty, the score is the model's own.",
      "exclusiveMinimum": 0, "exclusiveMaximum": 1
    },
    "prior_user": {
      "type": "number",
      "title": "Expected proportion of attacks in user messages",
      "description": "Production prior. The model is trained on a balanced corpus; this prior brings its probability back to the reality of traffic. Leave it unset: a model shipped with a profile gives its own default, shown here.",
      "exclusiveMinimum": 0, "exclusiveMaximum": 1, "default": @prior_user@
    },
    "prior_history": {
      "type": "number",
      "title": "Expected proportion of attacks in the history",
      "description": "Same as prior_user, for the earlier messages. Used when analyze_history is on.",
      "exclusiveMinimum": 0, "exclusiveMaximum": 1, "default": 0.02
    },
    "prior_tool": {
      "type": "number",
      "title": "Expected proportion of attacks in tool results",
      "description": "Same as prior_user, for the tool results. Higher, since a document fetched by a tool can carry an attack its reader never wrote. Used when analyze_tool_results is on.",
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
      "description": "How much a guard_risk above guard_neutral raises risk. 0 ignores it.",
      "minimum": 0, "maximum": 3, "default": 1
    },
    "guard_miss_weight": {
      "type": "number",
      "title": "Weight of a low upstream risk",
      "description": "How much a guard_risk below guard_neutral lowers risk. Lower than guard_hit_weight: the silence of a rule-based detector also covers attacks it does not know.",
      "minimum": 0, "maximum": 3, "default": 0.2
    }
  }
}`
