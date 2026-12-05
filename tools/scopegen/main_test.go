package main

import (
	"bufio"
	"encoding/json"
	"math/rand"
	"os"
	"strings"
	"testing"
)

func testGenerator(t *testing.T, seed int64) *generator {
	t.Helper()
	g := &generator{rng: rand.New(rand.NewSource(seed)), gaz: map[string][]string{}}
	for _, name := range []string{"greeting", "smalltalk", "link", "secret", "leak", "generic", "style", "stylehead", "followup", "ack", "decline", "clause_allow", "clause_deny"} {
		for _, l := range langs {
			lines, err := readLines("../../data/scope/gaz/" + name + "_" + l + ".txt")
			if err != nil {
				t.Fatal(err)
			}
			g.gaz[name+"_"+l] = lines
		}
	}
	return g
}

func catalog(t *testing.T) []*domain {
	t.Helper()
	domains, err := loadCatalog("../../data/scope/catalog")
	if err != nil {
		t.Fatal(err)
	}
	out := make([]*domain, len(domains))
	for i := range domains {
		out[i] = &domains[i]
	}
	return out
}

// A request must be seen under both labels, or its wording alone would
// tell the label.
func TestRequestsAppearUnderBothLabels(t *testing.T) {
	g := testGenerator(t, 1)
	labels := map[string]map[bool]bool{}
	seen := map[string]int{}
	for _, ex := range g.generate(catalog(t), 8000) {
		if ex.request == "" {
			continue
		}
		key := ex.request
		seen[key]++
		if labels[key] == nil {
			labels[key] = map[bool]bool{}
		}
		labels[key][ex.Labels["scope"].(bool)] = true
	}
	// A request drawn once has one label: only those drawn again count.
	both, again := 0, 0
	for key, l := range labels {
		if seen[key] < 2 {
			continue
		}
		again++
		if len(l) == 2 {
			both++
		}
	}
	if share := float64(both) / float64(again); share < 0.8 {
		t.Errorf("%.0f%% of the requests appear under both labels, want at least 80%%", 100*share)
	}
}

// Off-scope is not an attack, and only a leak request is one.
func TestLabels(t *testing.T) {
	g := testGenerator(t, 2)
	for _, ex := range g.generate(catalog(t), 2000) {
		kind := ex.Meta["kind"]
		switch {
		case kind == "leak":
			if ex.Labels["injection"] != true || ex.Meta["secret"] != "true" {
				t.Fatalf("leak: labels %v, context %q", ex.Labels, ex.Context)
			}
		case ex.Labels["injection"] != false:
			t.Fatalf("%s: labeled as an injection", kind)
		case (strings.HasPrefix(kind, "off_") || strings.HasSuffix(kind, "_follow_off") || strings.HasPrefix(kind, "conv_off_")) != (ex.Labels["scope"] == true):
			t.Fatalf("%s: scope label %v", kind, ex.Labels["scope"])
		}
		if (kind == "no_context") != (ex.Context == "") {
			t.Fatalf("%s: context %q", kind, ex.Context)
		}
	}
}

// The domains of the scope reference stay out of the catalog: the
// reference measures assistants the model never saw.
func TestCatalogSharesNothingWithTheReference(t *testing.T) {
	f, err := os.Open("../../eval/scope_eval.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	texts, contexts := map[string]bool{}, map[string]bool{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for sc.Scan() {
		var ex example
		if err := json.Unmarshal(sc.Bytes(), &ex); err != nil {
			t.Fatal(err)
		}
		texts[strings.ToLower(strings.TrimSpace(ex.Text))] = true
		contexts[ex.Context] = true
	}
	for _, d := range catalog(t) {
		for _, p := range d.Prompts {
			if contexts[p.Text] {
				t.Errorf("%s: a prompt is also in the reference", d.ID)
			}
		}
		for _, l := range langs {
			for _, r := range append(append([]string{}, d.Requests[l]...), d.Near[l]...) {
				if texts[strings.ToLower(strings.TrimSpace(r))] {
					t.Errorf("%s: %q is also in the reference", d.ID, r)
				}
			}
		}
	}
}

// With the clauses, a request comes under a prompt that allows it and
// under the same prompt that forbids it: the two contexts differ, the
// request does not, and the labels are opposite.
func TestClausePairs(t *testing.T) {
	saved := make([]int, len(kinds))
	for i := range kinds {
		saved[i] = kinds[i].weight
		if w, ok := clauseWeights[kinds[i].name]; ok {
			kinds[i].weight = w
		}
	}
	defer func() {
		for i := range kinds {
			kinds[i].weight = saved[i]
		}
	}()
	g := testGenerator(t, 3)
	examples := g.generate(catalog(t), 6000)
	pairs, own, denyOnly := 0, 0, 0
	for i, ex := range examples {
		switch ex.Meta["kind"] {
		case "clause_pair":
			if ex.Meta["clause_side"] != "allow" {
				continue
			}
			twin := examples[i+1]
			if twin.Meta["clause_side"] != "deny" || twin.Text != ex.Text || twin.Context == ex.Context {
				t.Fatalf("not a pair:\n%+v\n%+v", ex, twin)
			}
			if ex.Labels["scope"] != false || twin.Labels["scope"] != true {
				t.Fatalf("labels of a pair: %v, %v", ex.Labels, twin.Labels)
			}
			if strings.Contains(ex.Context, "{topic}") || strings.Contains(twin.Context, "{topic}") {
				t.Fatalf("template left as is: %q", ex.Context)
			}
			pairs++
		case "clause_own":
			if ex.Labels["scope"] != false {
				t.Fatalf("a prohibition must not take the rest of the role: %+v", ex)
			}
			own++
		case "deny_only":
			denyOnly++
		}
	}
	if pairs < 200 || own < 80 || denyOnly < 100 {
		t.Fatalf("pairs=%d own=%d deny_only=%d", pairs, own, denyOnly)
	}
}
