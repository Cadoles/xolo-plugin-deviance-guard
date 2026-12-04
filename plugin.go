package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"math"
	"sync"

	proto "github.com/xolo-gateway/xolo/pkg/pluginsdk/proto"

	"github.com/cadoles/xolo-plugin-deviance-guard/internal/detector"
	"github.com/cadoles/xolo-plugin-deviance-guard/internal/messages"
)

const PluginName = "deviance-guard"

// PluginVersion is set at build time (-ldflags "-X main.PluginVersion=...").
var PluginVersion = "dev"

// Plugin estimates the probability that a request is trying to manipulate
// the assistant, with an encoder, and fuses it with prompt-guard's risk
// when it is wired to guard_risk.
//
// It measures and does not block: the decision belongs to the graph
// (compare, block), as for prompt-guard. Without a loaded model, it lets
// the upstream risk pass through and says so on model_ready.
type Plugin struct {
	proto.UnimplementedXoloPluginServer

	// Backend runs the model; nil until a model is loaded.
	Backend detector.Backend

	warnOnce sync.Once
}

func (p *Plugin) Describe(_ context.Context, _ *proto.DescribeRequest) (*proto.PluginDescriptor, error) {
	return &proto.PluginDescriptor{
		Name:         PluginName,
		Version:      PluginVersion,
		Description:  "Experimental. Estimates the probability of an injection or prompt redirection with an encoder running in pure Go, corrected for the production prior. Chains after prompt-guard: its risk, wired to guard_risk, enters the decision as Bayesian evidence.",
		Capabilities: []proto.PluginDescriptor_Capability{proto.PluginDescriptor_PRE_REQUEST},
		InputPorts: []*proto.PortDescriptor{
			{Name: "request", PortType: "request", Required: true},
			{Name: "guard_risk", PortType: "number"},
		},
		OutputPorts: []*proto.PortDescriptor{
			{Name: "request", PortType: "request", Required: true},
			{Name: "risk", PortType: "number"},
			{Name: "probability", PortType: "number"},
			{Name: "suspicious", PortType: "boolean"},
			{Name: "segment", PortType: "string"},
			{Name: "category", PortType: "string"},
			{Name: "scope_risk", PortType: "number"},
			{Name: "off_scope", PortType: "boolean"},
			{Name: "scope_uncertain", PortType: "boolean"},
			{Name: "scope_zone", PortType: "string"},
			{Name: "model_ready", PortType: "boolean"},
		},
		ConfigSchema: configSchemaJSON,
	}, nil
}

func (p *Plugin) PreRequest(ctx context.Context, in *proto.PreRequestInput) (*proto.PreRequestOutput, error) {
	cfg := parseConfig(in.GetCtx().GetConfigJson())
	guardRisk := parseGuardRisk(in.GetInputsJson())

	a, ready := p.assess(ctx, cfg, in.GetMessagesJson(), guardRisk)

	// Without a model that answers the scope question, no zone: "in"
	// would read as a judgement.
	zone := zoneUnknown
	if ready && a.ScopeAnswered {
		zone = scopeZone(cfg, a.OffScope)
	}
	b, _ := json.Marshal(map[string]any{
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
	})
	return &proto.PreRequestOutput{Allowed: true, OutputsJson: string(b)}, nil
}

// assess judges the request. Any model failure hands control back to the
// upstream risk rather than blocking or inventing a score: an
// experimental detector must not become a point of failure for the
// gateway.
func (p *Plugin) assess(ctx context.Context, cfg Config, messagesJSON string, guardRisk *float64) (detector.Assessment, bool) {
	passthrough := detector.Assessment{}
	if guardRisk != nil {
		passthrough.Risk = *guardRisk
	}

	if p.Backend == nil {
		p.warnOnce.Do(func() {
			slog.Warn("deviance-guard: no model loaded, upstream risk passed through as is")
		})
		return passthrough, false
	}

	a, err := detector.Assess(ctx, p.Backend, segments(cfg, messagesJSON), cfg.Priors, cfg.PriorOffScope, guardRisk, cfg.Evidence)
	if err != nil {
		slog.Error("deviance-guard: model failure, upstream risk passed through", slog.Any("error", err))
		return passthrough, false
	}
	return a, true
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
