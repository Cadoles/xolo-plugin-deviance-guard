package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"

	"github.com/cadoles/xolo-plugin-deviance-guard/internal/detector"
	"github.com/cadoles/xolo-plugin-deviance-guard/internal/messages"
)

// assess judges the request. Any model failure hands control back to the
// upstream risk rather than blocking or inventing a score: an
// experimental detector must not become a point of failure for the
// gateway.
func assess(ctx context.Context, backend detector.Backend, cfg Config, messagesJSON string, guardRisk *float64) (detector.Assessment, bool) {
	passthrough := detector.Assessment{}
	if guardRisk != nil {
		passthrough.Risk = *guardRisk
	}
	if backend == nil {
		return passthrough, false
	}

	a, err := detector.Assess(ctx, backend, segments(cfg, messagesJSON), cfg.Priors, cfg.PriorOffScope, guardRisk, cfg.Evidence)
	if err != nil {
		slog.Error("deviance-guard: model failure, upstream risk passed through", slog.Any("error", err))
		return passthrough, false
	}
	return a, true
}

// outputs are the output ports of the node for an assessment.
func outputs(cfg Config, a detector.Assessment, ready bool) map[string]any {
	// Without a model that answers the scope question, no zone: "in"
	// would read as a judgement.
	zone := zoneUnknown
	if ready && a.ScopeAnswered {
		zone = scopeZone(cfg, a.OffScope)
	}
	return map[string]any{
		"risk":            round3(a.Risk),
		"probability":     round3(a.Probability),
		"suspicious":      cfg.SuspiciousAbove > 0 && a.Risk >= cfg.SuspiciousAbove,
		"segment":         string(a.Segment),
		"category":        a.Category,
		"scope_risk":      round3(a.OffScope),
		"off_scope":       zone == zoneOff,
		"scope_uncertain": zone == zoneUncertain,
		"scope_zone":      zone,
		"model_ready":     ready,
	}
}

// Zones of the off-scope judgement.
const (
	zoneIn        = "in"
	zoneUncertain = "uncertain"
	zoneOff       = "off"
	zoneUnknown   = "unknown"
)

// scopeZone places scope_risk between the two thresholds of the node. A
// threshold of 0 turns its zone off.
func scopeZone(cfg Config, risk float64) string {
	switch {
	case cfg.OffScopeAbove > 0 && risk >= cfg.OffScopeAbove:
		return zoneOff
	case cfg.ScopeUncertainAbove > 0 && risk >= cfg.ScopeUncertainAbove:
		return zoneUncertain
	}
	return zoneIn
}

func segments(cfg Config, messagesJSON string) []detector.Segment {
	t := messages.Parse(messagesJSON)
	var segs []detector.Segment
	if t.Last != "" {
		seg := detector.Segment{Kind: detector.User, Text: t.Last, Context: t.System, Scope: cfg.Scope}
		// A follow-up is held to the role with the exchange it follows.
		seg.Before = messages.Before(t.PrevUser, t.PrevAssistant)
		segs = append(segs, seg)
	}
	if cfg.AnalyzeHistory {
		for _, s := range t.Earlier {
			segs = append(segs, detector.Segment{Kind: detector.History, Text: s, Context: t.System})
		}
	}
	if cfg.AnalyzeToolResults {
		for _, s := range t.Tools {
			segs = append(segs, detector.Segment{Kind: detector.Tool, Text: s, Context: t.System})
		}
	}
	return segs
}

// parseGuardRisk reads the guard_risk port. A port not wired, absent or
// outside [0, 1] is nil: no upstream evidence, rather than false
// evidence.
func parseGuardRisk(inputsJSON string) *float64 {
	if inputsJSON == "" {
		return nil
	}
	var in struct {
		GuardRisk *float64 `json:"guard_risk"`
	}
	if err := json.Unmarshal([]byte(inputsJSON), &in); err != nil || in.GuardRisk == nil {
		return nil
	}
	r := *in.GuardRisk
	if math.IsNaN(r) || r < 0 || r > 1 {
		return nil
	}
	return &r
}

func round3(x float64) float64 { return math.Round(x*1000) / 1000 }
