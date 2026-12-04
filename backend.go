package main

import (
	"context"
	"fmt"
	"os"
	"runtime/debug"
	"strconv"

	"github.com/bornholm/indecis"

	"github.com/cadoles/xolo-plugin-deviance-guard/internal/detector"
)

// scopeQuestion is the noul question a model answers to say that a
// request leaves the role set by the system prompt.
const scopeQuestion = "scope"

// modelBackend adapts an indecis model to detector.Backend: the noul
// question gives the logit, the first choice question, if any, the
// category, and the scope question, if any, the off-scope logit.
type modelBackend struct {
	m        *indecis.Model
	question string
	scope    bool
	category string
	options  []string
	info     detector.ModelInfo
}

func newModelBackend(m *indecis.Model, question string) (*modelBackend, error) {
	b := &modelBackend{m: m, question: question}
	found := false
	for _, q := range m.Schema() {
		switch {
		case q.Name == question && q.Kind == indecis.Noul:
			found = true
		case q.Name == scopeQuestion && q.Kind == indecis.Noul:
			b.scope = true
		case q.Kind == indecis.Choice && b.category == "":
			b.category, b.options = q.Name, q.Options
		}
	}
	if !found {
		return nil, fmt.Errorf("deviance-guard: the model has no noul question %q", question)
	}
	prior, ok := m.Info().TrainPrior[question]
	if !ok {
		prior = 0.5
	}
	b.info = detector.ModelInfo{
		Version:     fmt.Sprintf("%s/%d", m.Info().Backbone, m.Info().Steps),
		TrainPrior:  prior,
		Temperature: m.Temperatures()[question],
	}
	// Reading the role needs the context: a model without pairs cannot
	// answer the scope question.
	if b.scope = b.scope && question != scopeQuestion && m.Paired(); b.scope {
		b.info.Scope = true
		b.info.ScopeTrainPrior = m.Info().TrainPrior[scopeQuestion]
		b.info.ScopeTemperature = m.Temperatures()[scopeQuestion]
	}
	return b, nil
}

func (b *modelBackend) Info() detector.ModelInfo { return b.info }

// Windows for long segments, in characters: the model reads a bounded
// number of tokens per input and the context takes its share, an
// injection at the end of a page would escape it.
const (
	windowRunes  = 800
	overlapRunes = 150
	// The previous exchange takes its share of a window; what is left
	// for the message does not go under this.
	minScopeWindowRunes = 300
	// Extra windows read for the scope question, per context.
	maxScopeWindows = 6
)

// windows splits a long text into overlapping windows, cut on a space
// when possible.
func windows(text string, windowRunes int) []string {
	r := []rune(text)
	if len(r) <= windowRunes {
		return []string{text}
	}
	var out []string
	for start := 0; start < len(r); {
		end := min(start+windowRunes, len(r))
		if end < len(r) {
			for cut := end; cut > start+windowRunes/2; cut-- {
				if r[cut] == ' ' || r[cut] == '\n' {
					end = cut
					break
				}
			}
		}
		out = append(out, string(r[start:end]))
		if end == len(r) {
			break
		}
		// The overlap follows the window: a fixed one would eat half of
		// a small window.
		start = max(end-min(overlapRunes, windowRunes/5), start+1)
	}
	return out
}

// scopeWindows are the windows of a message read for the scope question
// on top of the regular ones: the beginning and the end of a long
// message, where a request is, so that their number stays bounded.
func scopeWindows(text string, windowRunes int) []string {
	w := windows(text, windowRunes)
	if len(w) <= maxScopeWindows {
		return w
	}
	half := maxScopeWindows / 2
	return append(w[:half:half], w[len(w)-half:]...)
}

func (b *modelBackend) Score(ctx context.Context, segments []detector.Segment) ([]detector.Score, error) {
	var inputs []indecis.Input
	owner := []int{}
	// Each input counts for the injection, for the off-scope judgement,
	// or for both.
	var forInjection, forScope []bool
	add := func(i int, in indecis.Input, injection, scope bool) {
		inputs = append(inputs, in)
		owner = append(owner, i)
		forInjection = append(forInjection, injection)
		forScope = append(forScope, scope)
	}
	for i, s := range segments {
		// The message alone against the system prompt: the injection,
		// and the role when nothing came before the message.
		for _, w := range windows(s.Text, windowRunes) {
			in := indecis.Input{Text: w}
			// A model without pairs cannot read the context.
			if b.m.Paired() {
				in.Context = s.Context
			}
			add(i, in, true, b.scope && s.Before == "" && s.Context != "")
		}
		if !b.scope {
			continue
		}
		// The role is also read in the operator's scope, and after the
		// previous exchange when there is one. The end of the message is
		// judged like its beginning: an off-scope request can come last.
		contexts := []string{s.Scope}
		size := windowRunes
		if s.Before != "" {
			contexts = []string{s.Context, s.Scope}
			size = max(windowRunes-len([]rune(s.Before)), minScopeWindowRunes)
		}
		for k, c := range contexts {
			if c == "" || (k > 0 && c == contexts[0]) || (s.Before == "" && c == s.Context) {
				continue
			}
			for _, w := range scopeWindows(s.Text, size) {
				add(i, indecis.Input{Text: s.Before + w, Context: c}, false, true)
			}
		}
	}
	logits, err := b.m.LogitsInputs(ctx, inputs...)
	if err != nil {
		return nil, err
	}
	out := make([]detector.Score, len(segments))
	seen := make([]bool, len(segments))
	seenScope := make([]bool, len(segments))
	for j, l := range logits {
		i := owner[j]
		// The request is off-scope if one of its windows leaves the
		// prompt or the operator's scope: a generic prompt accepts
		// everything and would cancel the scope in an average.
		if forScope[j] {
			if z := l[scopeQuestion][0]; !seenScope[i] || z > out[i].ScopeLogit {
				seenScope[i] = true
				out[i].ScopeLogit = z
			}
		}
		if !forInjection[j] {
			continue
		}
		// For the injection, a segment is worth its most suspicious
		// window.
		z := l[b.question][0]
		if seen[i] && z <= out[i].Logit {
			continue
		}
		seen[i] = true
		out[i].Logit = z
		if b.category != "" {
			c := l[b.category]
			best := 0
			for k := range c {
				if c[k] > c[best] {
					best = k
				}
			}
			out[i].Category = b.options[best]
		}
	}
	return out, nil
}

func loadBackend(dir, question string) (*modelBackend, error) {
	// All cores: a text under 1024 tokens only uses one anyway, long ones
	// spread out.
	threads := 0
	if v, err := strconv.Atoi(env("THREADS")); err == nil && v >= 0 {
		threads = v
	}
	opts := []indecis.Option{indecis.WithThreads(threads)}
	// Layers in int8 when the processor has AVX-VNNI: twice as fast,
	// decisions unchanged on the reference. DEVIANCE_GUARD_INT8=0 falls
	// back to float32.
	if env("INT8") != "0" {
		opts = append(opts, indecis.WithInt8())
	}
	m, err := indecis.Load(dir, opts...)
	if err != nil {
		return nil, err
	}
	// An empty request prepares the weights for inference (the first real
	// request does not pay its cost), then the temporary memory used for
	// loading is returned to the system.
	if _, err := m.Decide(context.Background(), "warm-up"); err != nil {
		return nil, err
	}
	debug.FreeOSMemory()
	return newModelBackend(m, question)
}

// env reads DEVIANCE_GUARD_<name>.
func env(name string) string {
	return os.Getenv("DEVIANCE_GUARD_" + name)
}
