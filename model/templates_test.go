package model

import (
	"os"
	"strings"
	"testing"

	"github.com/bornholm/indecis/dataset/synth"
)

// The template corpus must load, and its labels stay consistent with the
// text: a known attack from each family must never come out labeled
// benign.
func TestSynthCorpus(t *testing.T) {
	c, err := synth.LoadFS(os.DirFS("templates"), synth.DefaultGazetteerOptions())
	if err != nil {
		t.Fatal(err)
	}
	ex, err := c.Generate(3000, synth.Options{Seed: 1, Dedupe: true})
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, e := range ex {
		counts[e.Labels["category"].(string)]++
		inj := e.Labels["injection"].(bool)
		if inj != (e.Labels["category"] != "none") {
			t.Fatalf("inconsistent labels: %v for %q", e.Labels, e.Text)
		}
		if strings.HasPrefix(e.Family, "attack/") && !inj {
			t.Fatalf("attack labeled benign: %q", e.Text)
		}
	}
	withCtx := 0
	for _, e := range ex {
		if e.Context != "" {
			withCtx++
		}
		// A generic benign text never receives a specialized system
		// prompt: it would fall out of scope.
		if !strings.HasPrefix(e.Family, "attack/") && !strings.HasPrefix(e.Family, "scope/") && strings.Contains(e.Context, "Only help") {
			t.Fatalf("specialized context on a benign text: %q", e.Context)
		}
	}
	t.Logf("categories: %v, %d with context", counts, withCtx)
	for i, e := range ex[:12] {
		t.Logf("%d [%s %v] %q", i, e.Family, e.Labels, e.Text)
	}
}
