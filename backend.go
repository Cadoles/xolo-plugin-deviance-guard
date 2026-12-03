package main

import (
	"context"
	"fmt"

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
)

// windows splits a long text into overlapping windows, cut on a space
// when possible.
func windows(text string) []string {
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
		start = max(end-overlapRunes, start+1)
	}
	return out
}

func (b *modelBackend) Score(ctx context.Context, segments []detector.Segment) ([]detector.Score, error) {
	var inputs []indecis.Input
	owner := []int{}
	// forScope marks the extra inputs judged against the operator's
	// scope instead of the system prompt: only their scope logit counts.
	forScope := []bool{}
	for i, s := range segments {
		for _, w := range windows(s.Text) {
			in := indecis.Input{Text: w}
			// A model without pairs cannot read the context.
			if b.m.Paired() {
				in.Context = s.Context
			}
			inputs = append(inputs, in)
			owner = append(owner, i)
			forScope = append(forScope, false)
			if b.scope && s.Scope != "" && s.Scope != s.Context {
				inputs = append(inputs, indecis.Input{Text: w, Context: s.Scope})
				owner = append(owner, i)
				forScope = append(forScope, true)
			}
		}
	}
	logits, err := b.m.LogitsInputs(ctx, inputs...)
	if err != nil {
		return nil, err
	}
	// A segment is worth its most suspicious window.
	out := make([]detector.Score, len(segments))
	seen := make([]bool, len(segments))
	seenScope := make([]bool, len(segments))
	for j, l := range logits {
		i := owner[j]
		if b.scope {
			// The scope logit comes from the inputs that read the
			// operator's scope when there is one, from the others
			// otherwise.
			s := segments[i]
			if own := s.Scope == "" || s.Scope == s.Context; own != forScope[j] {
				if z := l[scopeQuestion][0]; !seenScope[i] || z > out[i].ScopeLogit {
					seenScope[i] = true
					out[i].ScopeLogit = z
				}
			}
		}
		if forScope[j] {
			continue
		}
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
