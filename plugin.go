//go:build !js

package main

import (
	"context"
	"encoding/json"
	"log/slog"
	"sync"

	"github.com/xolo-gateway/xolo/pkg/pluginsdk"
	proto "github.com/xolo-gateway/xolo/pkg/pluginsdk/proto"

	"github.com/cadoles/xolo-plugin-deviance-guard/internal/detector"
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

	// Profile holds the defaults the loaded model was shipped with; nil,
	// the defaults of the plugin apply.
	Profile *Config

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
	cfg := p.config(in.GetCtx().GetConfigJson())
	guardRisk := parseGuardRisk(in.GetInputsJson())

	// The host leaves MessagesJson empty when the messages are those of the
	// request body, carried once in Model: read them through the SDK.
	a, ready := p.assess(ctx, cfg, pluginsdk.PreRequestMessages(in), guardRisk)

	b, _ := json.Marshal(outputs(cfg, a, ready))
	return &proto.PreRequestOutput{Allowed: true, OutputsJson: string(b)}, nil
}

// config reads a node configuration over the profile of the loaded model,
// or over the defaults of the plugin when the model has none.
func (p *Plugin) config(raw string) Config {
	if p.Profile != nil {
		return parseConfigOver(*p.Profile, raw)
	}
	return parseConfig(raw)
}

func (p *Plugin) assess(ctx context.Context, cfg Config, messagesJSON string, guardRisk *float64) (detector.Assessment, bool) {
	if p.Backend == nil {
		p.warnOnce.Do(func() {
			slog.Warn("deviance-guard: no model loaded, upstream risk passed through as is")
		})
	}
	return assess(ctx, p.Backend, cfg, messagesJSON, guardRisk)
}
