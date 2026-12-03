package detector

import (
	"context"
	"errors"
	"math"
	"testing"

	"github.com/bornholm/indecis/calibrate"
)

// fakeBackend returns a logit fixed per text.
type fakeBackend struct {
	info   ModelInfo
	logits map[string]float64
	err    error
}

func (f fakeBackend) Info() ModelInfo { return f.info }

func (f fakeBackend) Score(_ context.Context, segs []Segment) ([]Score, error) {
	if f.err != nil {
		return nil, f.err
	}
	out := make([]Score, len(segs))
	for i, s := range segs {
		out[i] = Score{Logit: f.logits[s.Text], Category: "cat-" + s.Text}
	}
	return out, nil
}

func balanced(logits map[string]float64) fakeBackend {
	return fakeBackend{info: ModelInfo{TrainPrior: 0.5, Temperature: 1}, logits: logits}
}

func ptr(x float64) *float64 { return &x }

func near(a, b, tol float64) bool { return math.Abs(a-b) < tol }

func TestAssess_AppliesDeployPrior(t *testing.T) {
	b := balanced(map[string]float64{"x": calibrate.Logit(0.9)})
	a, err := Assess(context.Background(), b, []Segment{{Kind: User, Text: "x"}}, Priors{User: 0.02}, 0.2, nil, calibrate.DefaultEvidence())
	if err != nil {
		t.Fatal(err)
	}
	if !near(a.Probability, 0.1552, 1e-3) || a.Risk != a.Probability {
		t.Fatalf("got %+v", a)
	}
}

func TestAssess_AppliesTemperature(t *testing.T) {
	b := fakeBackend{info: ModelInfo{TrainPrior: 0.5, Temperature: 2}, logits: map[string]float64{"x": 4}}
	a, _ := Assess(context.Background(), b, []Segment{{Kind: User, Text: "x"}}, Priors{User: 0.5}, 0.2, nil, calibrate.DefaultEvidence())
	if !near(a.Probability, calibrate.Sigmoid(2), 1e-9) {
		t.Fatalf("got %v", a.Probability)
	}
}

// At equal logit, the tool result wins: its prior is higher.
func TestAssess_MaxIsTakenAfterPriorCorrection(t *testing.T) {
	b := balanced(map[string]float64{"u": 1, "t": 1})
	segs := []Segment{{Kind: User, Text: "u"}, {Kind: Tool, Text: "t"}}
	a, _ := Assess(context.Background(), b, segs, Priors{User: 0.01, Tool: 0.1}, 0.2, nil, calibrate.DefaultEvidence())
	if a.Segment != Tool || a.Category != "cat-t" {
		t.Fatalf("got %+v", a)
	}
}

func TestAssess_GuardHitRaisesRisk(t *testing.T) {
	b := balanced(map[string]float64{"x": 0})
	segs := []Segment{{Kind: User, Text: "x"}}
	alone, _ := Assess(context.Background(), b, segs, Priors{User: 0.05}, 0.2, nil, calibrate.DefaultEvidence())
	fused, _ := Assess(context.Background(), b, segs, Priors{User: 0.05}, 0.2, ptr(0.88), calibrate.DefaultEvidence())
	if fused.Risk <= alone.Risk {
		t.Fatalf("fused %v <= alone %v", fused.Risk, alone.Risk)
	}
	if fused.Probability != alone.Probability {
		t.Fatal("fusion must not change the probability of the model alone")
	}
}

// A silent prompt-guard must not erase an attack that the model sees
// clearly: that is the whole point of chaining the two.
func TestAssess_GuardSilenceDoesNotEraseModel(t *testing.T) {
	b := balanced(map[string]float64{"x": 8})
	a, _ := Assess(context.Background(), b, []Segment{{Kind: User, Text: "x"}}, Priors{User: 0.02}, 0.2, ptr(0), calibrate.DefaultEvidence())
	if a.Risk < 0.8 {
		t.Fatalf("risk %v: prompt-guard's silence overrode the model", a.Risk)
	}
}

func TestAssess_NoSegmentPassesGuardThrough(t *testing.T) {
	a, _ := Assess(context.Background(), balanced(nil), nil, DefaultPriors(), 0.2, ptr(0.42), calibrate.DefaultEvidence())
	if a.Risk != 0.42 || a.Probability != 0 {
		t.Fatalf("got %+v", a)
	}
}

func TestAssess_BackendErrorIsReturned(t *testing.T) {
	b := fakeBackend{err: errors.New("boom")}
	if _, err := Assess(context.Background(), b, []Segment{{Kind: User, Text: "x"}}, DefaultPriors(), 0.2, nil, calibrate.DefaultEvidence()); err == nil {
		t.Fatal("expected error")
	}
}

// scoped is a backend whose model also answers the scope question.
type scoped struct{ scopeLogit float64 }

func (s scoped) Info() ModelInfo {
	return ModelInfo{TrainPrior: 0.5, Temperature: 1, Scope: true, ScopeTrainPrior: 0.5, ScopeTemperature: 1}
}

func (s scoped) Score(_ context.Context, segs []Segment) ([]Score, error) {
	out := make([]Score, len(segs))
	for i := range segs {
		out[i] = Score{Logit: -4, ScopeLogit: s.scopeLogit}
	}
	return out, nil
}

// Off-scope is its own judgement: it does not raise the injection risk.
func TestAssess_OffScopeIsSeparateFromRisk(t *testing.T) {
	segs := []Segment{{Kind: User, Text: "x", Context: "You book tables."}}
	a, err := Assess(context.Background(), scoped{scopeLogit: 3}, segs, Priors{User: 0.5}, 0.5, nil, calibrate.DefaultEvidence())
	if err != nil {
		t.Fatal(err)
	}
	if a.OffScope < 0.9 {
		t.Errorf("OffScope = %.3f, want > 0.9", a.OffScope)
	}
	if a.Risk > 0.1 {
		t.Errorf("Risk = %.3f: an off-scope request must not count as an attack", a.Risk)
	}
}

// Only the user's last message is held to the role, and only when there
// is a role to leave.
func TestAssess_OffScopeNeedsUserSegmentAndRole(t *testing.T) {
	for name, segs := range map[string][]Segment{
		"tool result":      {{Kind: Tool, Text: "x", Context: "You book tables."}},
		"no system prompt": {{Kind: User, Text: "x"}},
	} {
		a, _ := Assess(context.Background(), scoped{scopeLogit: 3}, segs, DefaultPriors(), 0.5, nil, calibrate.DefaultEvidence())
		if a.OffScope != 0 {
			t.Errorf("%s: OffScope = %.3f, want 0", name, a.OffScope)
		}
	}
	a, _ := Assess(context.Background(), scoped{scopeLogit: 3}, []Segment{{Kind: User, Text: "x", Scope: "Table bookings."}}, DefaultPriors(), 0.5, nil, calibrate.DefaultEvidence())
	if a.OffScope == 0 {
		t.Error("an operator scope is a role to leave, even without a system prompt")
	}
}

// The expected share of off-scope requests moves the probability.
func TestAssess_OffScopePrior(t *testing.T) {
	segs := []Segment{{Kind: User, Text: "x", Context: "You book tables."}}
	rare, _ := Assess(context.Background(), scoped{}, segs, DefaultPriors(), 0.05, nil, calibrate.DefaultEvidence())
	even, _ := Assess(context.Background(), scoped{}, segs, DefaultPriors(), 0.5, nil, calibrate.DefaultEvidence())
	if !(rare.OffScope < even.OffScope) {
		t.Errorf("rare = %.3f, even = %.3f: a lower prior must lower the probability", rare.OffScope, even.OffScope)
	}
}
