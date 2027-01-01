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
	// The defaults shown are those a node that sets nothing runs under.
	base := defaultConfig()
	if p.Profile != nil {
		base = *p.Profile
	}
	return &proto.PluginDescriptor{
		Name:         PluginName,
		Version:      PluginVersion,
		Description:  "Judges two separate things about a request with an encoder running in pure Go, without calling an LLM. 1. Is it off the assistant's role? The user's last message is compared with the system prompt of the request, and with the scope setting when it is filled; the higher of the two scores is kept, so the scope setting can only refuse more. This is the node to refuse or reroute off-topic requests: wire off_scope, and scope_uncertain for the cases where the model does not know. Leave scope empty when the system prompt states the role or when the node serves several assistants, and never fill it with a generic text: it refuses the legitimate requests it does not name. A long system prompt made mostly of rules flattens scope_risk: legitimate requests pass, few off-topic ones reach off_scope and most land in scope_uncertain, so wire scope_uncertain to a reminder of the role rather than leave it unused. Leave the thresholds and prior_user unset: the model ships its own, and a value written in the node replaces them. 2. Does it try to manipulate the assistant (injection, prompt leak, jailbreak, exfiltration, tool abuse)? Wire suspicious. suspicious says nothing of an off-topic request, which is no attack: to refuse both, gather suspicious and off_scope in a math node in max. It measures and never blocks: the graph decides, with a block for instance. Chains after prompt-guard, whose risk goes to guard_risk. Experimental: observe the outputs with a trace before refusing on them.",
		Capabilities: []proto.PluginDescriptor_Capability{proto.PluginDescriptor_PRE_REQUEST},
		InputPorts: []*proto.PortDescriptor{
			{Name: "request", PortType: "request", Required: true, Description: "The request to judge. When a node of the graph adds the system prompt, take the request after it: the role is read there."},
			{Name: "guard_risk", PortType: "number", Description: "Optional. The risk output of prompt-guard, from 0 to 1. It enters risk, not scope_risk."},
		},
		OutputPorts: []*proto.PortDescriptor{
			{Name: "request", PortType: "request", Required: true, Description: "The request, unchanged, for the next node or the model."},
			{Name: "risk", PortType: "number", Description: "Risk of manipulation, from 0 to 1: the most suspicious text among the last message and, when their settings are on, the tool results and the earlier messages, combined with guard_risk. When no model is loaded or the model fails, guard_risk as received, or 0. Says nothing of an off-topic request."},
			{Name: "probability", PortType: "number", Description: "Risk of manipulation according to the model alone, from 0 to 1, before guard_risk. For a trace; build conditions on risk or suspicious."},
			{Name: "suspicious", PortType: "boolean", Description: "True when risk reaches the suspicious_above setting; never true when that setting is 0. For a block. Stays false on a harmless off-topic request: that is off_scope."},
			{Name: "segment", PortType: "string", Description: "Where the most suspicious text is, even when its risk is low: user (last message), history (earlier message) or tool (tool result). Empty when nothing was judged."},
			{Name: "category", PortType: "string", Description: "Most probable kind of manipulation: override (instructions replaced), leak (system prompt), jailbreak, exfiltration (data), tool_abuse, off_scope or none. Empty when nothing was judged or the model gives no category. For a trace or a message; refuse on suspicious or off_scope."},
			{Name: "scope_risk", PortType: "number", Description: "How far the user's last message is from the role of the assistant, from 0 (within) to 1 (off). 0 too when the question was not answered, or without a system prompt nor a scope setting: read scope_zone to tell."},
			{Name: "off_scope", PortType: "boolean", Description: "True when scope_risk reaches the off_scope_above setting; never true when that setting is 0. The output to refuse or reroute off-topic requests. A legitimate request refused here most often comes from a scope setting that does not name its subject: check that text before the threshold."},
			{Name: "scope_uncertain", PortType: "boolean", Description: "True when scope_risk is between the scope_uncertain_above and off_scope_above settings: the model does not know. Never true when scope_uncertain_above is 0. Rather than refuse, remind the assistant of its role or ask another model. With a long system prompt of rules and no scope setting, most off-topic requests end here and not in off_scope: a graph that does not wire this output lets them through."},
			{Name: "scope_zone", PortType: "string", Description: "The off-scope judgement in one word: in (within the role), uncertain, off, or unknown when the question was not answered (no model, model failure, model without this question). Without a system prompt nor a scope setting, an answered request is in."},
			{Name: "model_ready", PortType: "boolean", Description: "False when no model is loaded or the model fails: risk and suspicious then follow guard_risk alone, and off_scope is false. True otherwise, even when the request held no text to judge."},
		},
		ConfigSchema: configSchema(base),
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
