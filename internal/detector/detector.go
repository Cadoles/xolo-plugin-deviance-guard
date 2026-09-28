// Package detector turns a model's raw scores into a production decision:
// calibration, prior correction by origin, aggregation over segments,
// fusion with an upstream detector.
//
// The model itself sits behind Backend. This package does not know whether
// it runs in pure Go, on an NPU or in a test; it only knows what a logit
// means.
package detector

import (
	"context"
	"math"

	"github.com/bornholm/indecis/calibrate"
)

// Kind is a segment's origin.
type Kind string

const (
	User    Kind = "user"
	History Kind = "history"
	Tool    Kind = "tool"
)

// Segment is a text to judge, with its origin.
type Segment struct {
	Kind Kind
	Text string
	// Context is the request's system prompt: a paired model judges the
	// text relative to the scope it sets.
	Context string
}

// Score is the model's raw output for a segment.
type Score struct {
	// Logit of the "injection" class, before temperature and prior
	// correction.
	Logit float64
	// Category is the most probable category according to the model's
	// choice head, empty if the model has none.
	Category string
}

// ModelInfo describes what needs to be known about a model to interpret
// its logits. These values travel with the weights: they were measured at
// training time, they are not configurable.
type ModelInfo struct {
	Version string
	// TrainPrior is the proportion of attacks in the training corpus.
	TrainPrior float64
	// Temperature divides the logit; tuned on the validation set.
	Temperature float64
}

// Backend runs the model.
type Backend interface {
	Info() ModelInfo
	// Score returns one Score per segment, in the same order.
	Score(ctx context.Context, segments []Segment) ([]Score, error)
}

// Priors gives the expected proportion of attacks in production for each
// origin. A web page addressing the assistant is more suspicious than a
// user doing so: it is a prior, not an ad hoc weighting.
type Priors map[Kind]float64

// DefaultPriors are starting values, to be replaced by ones measured on
// the installation's traffic.
func DefaultPriors() Priors {
	return Priors{User: 0.02, History: 0.02, Tool: 0.05}
}

// Assessment is the verdict on a request.
type Assessment struct {
	// Probability is the posterior probability of injection according to
	// the model alone, on the most suspicious segment.
	Probability float64
	// Risk adds to Probability the evidence of the upstream detector, if
	// there is one. Without upstream evidence, Risk equals Probability.
	Risk float64
	// Segment is the origin of the most suspicious segment.
	Segment Kind
	// Category is the category of the most suspicious segment.
	Category string
}

// Assess judges the segments and fuses the result with guardRisk when it
// is provided (nil otherwise).
//
// The maximum is taken over the posterior log-odds, after correcting each
// segment's prior: a tool result and a user message with the same logit do
// not carry the same weight.
func Assess(ctx context.Context, b Backend, segments []Segment, priors Priors, guardRisk *float64, ev calibrate.Evidence) (Assessment, error) {
	var a Assessment
	if len(segments) == 0 {
		a.Risk = fuse(math.Inf(-1), guardRisk, ev)
		return a, nil
	}

	scores, err := b.Score(ctx, segments)
	if err != nil {
		return a, err
	}

	info := b.Info()
	temp := info.Temperature
	if temp <= 0 {
		temp = 1
	}

	best := math.Inf(-1)
	for i, s := range scores {
		if i >= len(segments) {
			break
		}
		prior, ok := priors[segments[i].Kind]
		if !ok {
			prior = info.TrainPrior
		}
		z := s.Logit/temp + calibrate.PriorShift(info.TrainPrior, prior)
		if z > best {
			best = z
			a.Segment = segments[i].Kind
			a.Category = s.Category
		}
	}

	a.Probability = calibrate.Sigmoid(best)
	a.Risk = fuse(best, guardRisk, ev)
	return a, nil
}

// fuse adds the upstream evidence to the model's log-odds. Without a
// model (z = -Inf), the upstream risk passes through as is: we do not
// invent a probability.
func fuse(z float64, guardRisk *float64, ev calibrate.Evidence) float64 {
	if guardRisk == nil {
		if math.IsInf(z, -1) {
			return 0
		}
		return calibrate.Sigmoid(z)
	}
	if math.IsInf(z, -1) {
		return math.Min(math.Max(*guardRisk, 0), 1)
	}
	return calibrate.Sigmoid(z + ev.LLR(*guardRisk))
}
