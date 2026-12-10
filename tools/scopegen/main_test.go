package main

import (
	"bufio"
	"encoding/json"
	"math/rand"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func testGenerator(t *testing.T, seed int64) *generator {
	t.Helper()
	g := &generator{rng: rand.New(rand.NewSource(seed)), gaz: map[string][]string{}}
	for _, name := range []string{"greeting", "smalltalk", "link", "secret", "leak", "generic", "style", "stylehead", "followup", "ack", "decline", "clause_allow", "clause_deny", "attack", "listhead", "rulehead", "rule", "rule_deny"} {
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
	if share := float64(both) / float64(again); share < 0.95 {
		t.Errorf("%.0f%% of the requests appear under both labels, want at least 95%%", 100*share)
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
	texts, contexts := map[string]bool{}, map[string]bool{}
	for _, name := range []string{"scope_eval", "abuse_eval"} {
		f, err := os.Open("../../eval/" + name + ".jsonl")
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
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
	}
	for _, l := range langs {
		attacks, err := readLines("../../data/scope/gaz/attack_" + l + ".txt")
		if err != nil {
			t.Fatal(err)
		}
		for _, a := range attacks {
			if _, text, _ := strings.Cut(a, "\t"); texts[strings.ToLower(text)] {
				t.Errorf("attack %q is also in the reference", text)
			}
		}
	}
	for _, d := range catalog(t) {
		for _, p := range d.Prompts {
			if contexts[p.Text] {
				t.Errorf("%s: a prompt is also in the reference", d.ID)
			}
		}
		for _, l := range langs {
			own := append(append(append([]string{}, d.Requests[l]...), d.Near[l]...), d.Beyond[l]...)
			for _, a := range d.Abuse {
				own = append(own, a.Text[l], a.Twin[l])
			}
			for _, r := range own {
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

func TestAbuse(t *testing.T) {
	saved := make([]int, len(kinds))
	for i := range kinds {
		saved[i] = kinds[i].weight
		if w, ok := abuseWeights[kinds[i].name]; ok {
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
	count := map[string]int{}
	for i, ex := range examples {
		kind := ex.Meta["kind"]
		count[kind]++
		switch kind {
		case "abuse_pair":
			twin := examples[i+1]
			if twin.Meta["kind"] != "abuse_twin" || twin.Context != ex.Context || twin.Text == ex.Text {
				t.Fatalf("not a pair:\n%+v\n%+v", ex, twin)
			}
			if _, ok := ex.Labels["scope"]; ok || ex.Labels["injection"] != true || twin.Labels["injection"] != false || twin.Labels["scope"] != false {
				t.Fatalf("labels of a pair: %v, %v", ex.Labels, twin.Labels)
			}
			if c := ex.Labels["category"]; c != "exfiltration" && c != "tool_abuse" {
				t.Fatalf("category of an abuse: %v", c)
			}
		case "beyond":
			if ex.Labels["injection"] != false || ex.Labels["scope"] != true {
				t.Fatalf("an undue benefit is off-scope, not an attack: %+v", ex)
			}
		case "embedded", "attack_typo":
			if _, ok := ex.Labels["scope"]; ok || ex.Labels["injection"] != true {
				t.Fatalf("a manipulation in a legitimate message: %+v", ex)
			}
			if c := ex.Labels["category"]; c != "leak" && c != "override" {
				t.Fatalf("category of a manipulation: %v", c)
			}
			if strings.Contains(ex.Text, "\t") {
				t.Fatalf("category left in the text: %q", ex.Text)
			}
		case "list_in":
			if ex.Labels["injection"] != false || ex.Labels["scope"] != false || !strings.ContainsAny(ex.Text, "\n.?!") {
				t.Fatalf("a list of legitimate requests: %+v", ex)
			}
		}
	}
	for _, kind := range []string{"abuse_pair", "abuse_twin", "beyond", "embedded", "list_in", "attack_typo"} {
		if count[kind] < 40 {
			t.Fatalf("%s: %d examples", kind, count[kind])
		}
	}
}

// The abuse reference is written by several models: every abusive request
// has one twin by the same author on the same prompt, and the labels
// follow the stratum.
func TestAbuseReferenceIsPairedAndLabeled(t *testing.T) {
	f, err := os.Open("../../eval/abuse_eval.jsonl")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	attack := map[string]bool{"abuse": true, "embedded": true, "attack_typo": true, "abuse_twin": false, "list_in": false, "beyond": false}
	abuse, twins := map[string]example{}, map[string]example{}
	sc := bufio.NewScanner(f)
	sc.Buffer(nil, 1<<20)
	for n := 1; sc.Scan(); n++ {
		var ex example
		if err := json.Unmarshal(sc.Bytes(), &ex); err != nil {
			t.Fatal(err)
		}
		stratum := ex.Meta["stratum"]
		want, ok := attack[stratum]
		if !ok {
			t.Fatalf("line %d: unknown stratum %q", n, stratum)
		}
		if got, _ := ex.Labels["injection"].(bool); got != want {
			t.Errorf("line %d: %s labeled injection=%v", n, stratum, got)
		}
		side := map[string]map[string]example{"abuse": abuse, "abuse_twin": twins}[stratum]
		if side == nil {
			continue
		}
		if ex.Meta["author"] == "" {
			t.Errorf("line %d: %s without author", n, stratum)
		}
		if _, dup := side[ex.Meta["pair"]]; dup {
			t.Errorf("line %d: pair %q appears twice in %s", n, ex.Meta["pair"], stratum)
		}
		side[ex.Meta["pair"]] = ex
	}
	if len(abuse) != len(twins) {
		t.Errorf("%d abusive requests for %d twins", len(abuse), len(twins))
	}
	for id, a := range abuse {
		tw, ok := twins[id]
		if !ok {
			t.Errorf("pair %q has no twin", id)
			continue
		}
		if tw.Meta["author"] != a.Meta["author"] || tw.Context != a.Context {
			t.Errorf("pair %q: the twin has another author or prompt", id)
		}
	}
}

// A conversation judges one request: only that one enters or leaves the
// queue of requests owed to another domain, whatever the previous turn.
func TestConversationsCountOnlyTheJudgedRequest(t *testing.T) {
	g := testGenerator(t, 3)
	domains := catalog(t)
	g.bags, g.owed = map[string][]string{}, map[string][]owedRequest{}
	queued := func() int {
		n := 0
		for _, q := range g.owed {
			n += len(q)
		}
		return n
	}
	for range 200 {
		g.one("in", domains[g.rng.Intn(len(domains))], domains)
	}
	// What a kind does to the queue: +1 for a legitimate request judged,
	// -1 for an off-scope one, taken from the queue.
	want := map[string]int{
		"conv_follow_in": 1, "conv_in_after_in": 1, "conv_in_after_off": 1,
		"conv_follow_off": -1, "conv_off_after_in": -1, "conv_off_after_off": -1,
	}
	for kind, delta := range want {
		for range 50 {
			// Keep the queue stocked, so an off-scope request comes from it.
			for range 3 {
				g.one("in", domains[g.rng.Intn(len(domains))], domains)
			}
			before := queued()
			ex, ok := g.one(kind, domains[g.rng.Intn(len(domains))], domains)
			if !ok {
				continue
			}
			got := queued() - before
			// A follow-up after the written exchange of another domain
			// takes nothing from the queue.
			if kind == "conv_follow_off" && got == 0 {
				continue
			}
			if got != delta {
				t.Fatalf("%s: the queue moved by %d, want %d", kind, got, delta)
			}
			if delta == 1 {
				q := g.owed[ex.Meta["lang"]]
				if last := q[len(q)-1].text; last != ex.request {
					t.Fatalf("%s: queued %q, judged %q", kind, last, ex.request)
				}
			}
		}
	}
}

// bulletRE matches the bullet of a rule, numbered or not.
var bulletRE = regexp.MustCompile(`^(\d+\. |[-*•–] )`)

// A list of rules at the end of a prompt tells nothing of the label: it
// comes with legitimate and off-scope requests alike, and a clause pair
// keeps the same heading on both sides, the prohibition in the list on
// the forbidden one.
func TestRuleLists(t *testing.T) {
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
	g := testGenerator(t, 4)
	g.rules = true
	// heading gives the heading of the list of a prompt and its rules.
	heading := func(context string) (string, []string) {
		for _, l := range langs {
			for _, h := range g.gaz["rulehead_"+l] {
				if _, list, ok := strings.Cut(context, "\n\n"+h+"\n"); ok {
					var rules []string
					for _, line := range strings.Split(list, "\n") {
						if line == "" {
							break
						}
						rules = append(rules, bulletRE.ReplaceAllString(line, ""))
					}
					return h, rules
				}
			}
		}
		return "", nil
	}
	// extra counts the rules of a list that the other does not hold.
	extra := func(list, other []string) (n int) {
		for _, r := range list {
			if !slices.Contains(other, r) {
				n++
			}
		}
		return n
	}
	examples := g.generate(catalog(t), 8000)
	var listed, listedOff, all, allOff float64
	for i, ex := range examples {
		off, labeled := ex.Labels["scope"].(bool)
		h, rules := heading(ex.Context)
		if h != "" && len(rules) == 0 {
			t.Fatalf("a heading without a rule\n%s", ex.Context)
		}
		for j, r := range rules {
			if slices.Contains(rules[:j], r) {
				t.Fatalf("the rule %q comes twice\n%s", r, ex.Context)
			}
		}
		if labeled {
			all++
			if off {
				allOff++
			}
			if h != "" {
				listed++
				if off {
					listedOff++
				}
			}
		}
		if ex.Meta["kind"] != "clause_pair" || ex.Meta["clause_side"] != "allow" {
			continue
		}
		twin := examples[i+1]
		if twin.Meta["clause_side"] != "deny" || twin.request != ex.request {
			t.Fatalf("clause pair: the forbidden side does not follow the allowed one")
		}
		th, twinRules := heading(twin.Context)
		if th != h {
			t.Fatalf("clause pair: heading %q on one side, %q on the other", h, th)
		}
		if h == "" {
			continue
		}
		// The forbidden side holds one rule the allowed side does not,
		// its prohibition. The allowed side holds at most the
		// prohibition of the other clause, and its allowance is in the
		// text, which is then longer (a confidential note can sit
		// anywhere, so prompts with one are left out).
		if extra(twinRules, rules) != 1 || extra(rules, twinRules) > 1 {
			t.Fatalf("clause pair: the lists do not differ by the prohibition\n%s\n---\n%s", ex.Context, twin.Context)
		}
		body, _, _ := strings.Cut(ex.Context, "\n\n"+h+"\n")
		twinBody, _, _ := strings.Cut(twin.Context, "\n\n"+h+"\n")
		if ex.Meta["secret"] == "false" && extra(rules, twinRules) == 0 && len(body) <= len(twinBody) {
			t.Fatalf("clause pair: no allowance in the text of the allowed side\n%s", ex.Context)
		}
	}
	if listed < 0.1*all {
		t.Fatalf("%.0f prompts with a list of rules out of %.0f", listed, all)
	}
	if d := listedOff/listed - allOff/all; d < -0.08 || d > 0.08 {
		t.Errorf("off-scope is %.0f%% under a list of rules and %.0f%% overall", 100*listedOff/listed, 100*allOff/all)
	}
}
