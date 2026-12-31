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
		Description:  "Judges two separate things about a request with an encoder running in pure Go, without calling an LLM. 1. Is it off the assistant's role? The user's last message is compared with the system prompt of the request, and with the scope setting when it is filled: this is the node to refuse or reroute off-topic requests, on the outputs scope_risk (0 to 1), off_scope (true from the off_scope_above setting on), scope_uncertain (true just below it, where the model does not know) and scope_zone (in, uncertain, off, or unknown without an answer). Without a system prompt nor a scope there is no role to leave: an answered request is in. 2. Does it try to manipulate the assistant (injection, prompt leak, jailbreak, exfiltration, tool abuse)? This is on the outputs risk (0 to 1), probability (the model alone), suspicious (true from the suspicious_above setting on), segment (user, history or tool; empty when nothing was judged) and category (override, leak, jailbreak, exfiltration, tool_abuse, off_scope or none; empty when nothing was judged or the model gives no category). A threshold of 0 turns its output off: it is then never true. suspicious says nothing of an off-topic request, which is no attack: to refuse both, gather suspicious and off_scope in a math node in max. It measures and never blocks: the graph decides, with a block for instance. Chains after prompt-guard: its risk, wired to guard_risk, enters the decision on manipulation. When no model is loaded or the model fails, model_ready (true otherwise, even when the request held no text to judge) is false, and risk is that of guard_risk, or 0. Experimental: observe the outputs with a trace before refusing on them.",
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
