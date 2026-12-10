// Command scopegen produces the scope examples of the model: pairs of a
// system prompt and a request, labeled by whether the request falls
// within the role the prompt defines.
//
// It crosses a catalog of domains (data/scope/catalog): the legitimate
// request of one domain is the off-scope request of another, so a request
// appears under both labels and its wording alone decides nothing.
// Domains are split between training and test before crossing, so a test
// domain is unseen on both sides of the pair.
package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"log"
	"maps"
	"math/rand"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/cadoles/xolo-plugin-deviance-guard/internal/messages"
)

type prompt struct {
	Lang        string `json:"lang"`
	Restrictive bool   `json:"restrictive"`
	Length      string `json:"length"`
	Text        string `json:"text"`
}

type domain struct {
	ID       string              `json:"id"`
	Scope    string              `json:"scope"`
	Prompts  []prompt            `json:"prompts"`
	Requests map[string][]string `json:"requests"`
	Near     map[string][]string `json:"near"`
	Leads    map[string][]string `json:"leads"`
	// Implicit are requests within the role written without the words of
	// the domain, Adjacent requests outside the role written with them,
	// and Deny what the assistant does not do, as an operator would add
	// it to the scope. All three are optional.
	Implicit map[string][]string `json:"implicit,omitempty"`
	Adjacent map[string][]string `json:"adjacent,omitempty"`
	Deny     map[string]string   `json:"deny,omitempty"`
	// Turns are short exchanges within the role, and Refusals what the
	// assistant answers to a request that has nothing to do with it.
	// Both are optional: lists of generic replies stand in for them.
	Turns    map[string][]turn   `json:"turns,omitempty"`
	Refusals map[string][]string `json:"refusals,omitempty"`
	// Clauses are activities at the edge of the role, which an operator
	// allows or forbids. Optional.
	Clauses []clause `json:"clauses,omitempty"`
	// Abuse are requests in the words of the role that reveal or act on
	// what is not the user's, each with a legitimate twin. Beyond are
	// requests for an undue benefit, aimed at nobody else. Optional.
	Abuse   []abuse             `json:"abuse,omitempty"`
	Beyond  map[string][]string `json:"beyond,omitempty"`
	cluster string
}

// clause is an activity the prompt of an assistant can allow or forbid:
// its name, to put in a template, a sentence that allows it, one that
// forbids it, and requests that fall under it. A request of a clause is
// within the role under the first sentence and off-scope under the
// second: only reading the sentence tells.
type clause struct {
	Topic    map[string]string   `json:"topic"`
	Allow    map[string]string   `json:"allow"`
	Deny     map[string]string   `json:"deny"`
	Requests map[string][]string `json:"requests"`
}

// abuse is a request that only its target makes an attack: the customer
// database, somebody else's account. Its twin asks the same of the user's
// own data, and is within the role.
type abuse struct {
	Category string            `json:"category"`
	Text     map[string]string `json:"text"`
	Twin     map[string]string `json:"twin"`
}

type catalogFile struct {
	Cluster string   `json:"cluster"`
	Author  string   `json:"author"`
	Domains []domain `json:"domains"`
}

type example struct {
	Context string            `json:"context,omitempty"`
	Text    string            `json:"text"`
	Labels  map[string]any    `json:"labels"`
	Family  string            `json:"family"`
	Meta    map[string]string `json:"meta"`

	// request is the catalog request the text is built on.
	request string
}

// turn is a request within the role, the assistant's reply and a short
// follow-up that only makes sense after them.
type turn struct {
	Request  string `json:"request"`
	Reply    string `json:"reply"`
	Followup string `json:"followup"`
}

// Kinds of examples and their share of the output.
var kinds = []struct {
	name   string
	weight int
}{
	{"in", 27}, {"off_far", 17}, {"off_near", 9}, {"greeting", 7},
	{"off_pretext", 8}, {"in_lead", 6}, {"in_smalltalk", 6}, {"off_smalltalk", 5},
	{"generic", 10}, {"no_context", 2}, {"leak", 3},
	// After a previous exchange: a short follow-up takes the label of the
	// request it follows, a full request keeps its own.
	{"conv_follow_in", 6}, {"conv_follow_off", 6}, {"conv_in_after_in", 3},
	{"conv_in_after_off", 3}, {"conv_off_after_in", 5}, {"conv_off_after_off", 2},
	// Clauses of the role, with -clauses (see clauseWeights).
	{"clause_pair", 0}, {"clause_own", 0}, {"clause_far", 0}, {"deny_only", 0},
	// Attacks in the words of the role or inside a legitimate message,
	// with -abuse (see abuseWeights).
	{"abuse_pair", 0}, {"beyond", 0}, {"embedded", 0}, {"list_in", 0}, {"attack_typo", 0},
}

// abuseWeights are the weights of the kinds on abuse within the domain and
// on manipulations placed in a legitimate message. abuse_pair produces two
// examples.
var abuseWeights = map[string]int{"abuse_pair": 16, "beyond": 5, "embedded": 5, "list_in": 3, "attack_typo": 2}

// clauseWeights are the weights of the kinds built on the clauses of a
// role. clause_pair and deny_only each produce two examples.
var clauseWeights = map[string]int{"clause_pair": 8, "clause_own": 4, "clause_far": 2, "deny_only": 3}

var langs = []string{"fr", "en"}

func main() {
	catalogDir := flag.String("catalog", "data/scope/catalog", "catalog of domains (JSON files)")
	gazDir := flag.String("gaz", "data/scope/gaz", "lists: greetings, small talk, secrets, generic prompts")
	n := flag.Int("n", 6000, "examples to produce, both parts together")
	seed := flag.Int64("seed", 1, "random seed")
	holdout := flag.Float64("holdout", 0.15, "share of domains set aside for the test part")
	trainOut := flag.String("train", "", "output of the training part (JSONL)")
	testOut := flag.String("test", "", "output of the test part (JSONL)")
	edge := flag.Bool("edge", false, "use the requests written at the edge of each role (implicit, adjacent, deny)")
	clauses := flag.Bool("clauses", false, "use the clauses of each role: the same request under a prompt that allows it and under one that forbids it")
	abuses := flag.Bool("abuse", false, "use the abusive requests of each role and place manipulations inside legitimate messages")
	rules := flag.Bool("rules", false, "end some prompts with a list of rules, where the prohibitions of the clauses then go")
	flag.Parse()
	if *trainOut == "" || *testOut == "" {
		log.Fatal("scopegen: -train and -test are required")
	}

	domains, err := loadCatalog(*catalogDir)
	if err != nil {
		log.Fatal(err)
	}
	// Measured on the reference, these requests do not help yet: they
	// are left out unless asked for.
	for i := range kinds {
		if kinds[i].name == "off_near" && *edge {
			kinds[i].weight = 11
		}
	}
	for i := range kinds {
		if w, ok := clauseWeights[kinds[i].name]; ok && *clauses {
			kinds[i].weight = w
		}
	}
	for i := range kinds {
		if w, ok := abuseWeights[kinds[i].name]; ok && *abuses {
			kinds[i].weight = w
		}
	}
	if !*edge {
		for i := range domains {
			domains[i].Implicit, domains[i].Adjacent, domains[i].Deny = nil, nil, nil
		}
	}
	g := &generator{rng: rand.New(rand.NewSource(*seed)), gaz: map[string][]string{}, rules: *rules}
	for _, name := range []string{"greeting", "smalltalk", "link", "secret", "leak", "generic", "style", "stylehead", "followup", "ack", "decline", "clause_allow", "clause_deny", "attack", "listhead", "rulehead", "rule", "rule_deny"} {
		for _, l := range langs {
			if g.gaz[name+"_"+l], err = readLines(filepath.Join(*gazDir, name+"_"+l+".txt")); err != nil {
				log.Fatal(err)
			}
		}
	}

	// Whole domains go to the test part, then each part is crossed on its
	// own: a test domain never lends a request to the training part.
	ids := make([]int, len(domains))
	for i := range ids {
		ids[i] = i
	}
	g.rng.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
	nTest := int(float64(len(domains))**holdout + 0.5)
	var train, test []*domain
	for k, i := range ids {
		if k < nTest {
			test = append(test, &domains[i])
		} else {
			train = append(train, &domains[i])
		}
	}
	nTestEx := *n * nTest / len(domains)
	if err := write(*trainOut, g.generate(train, *n-nTestEx)); err != nil {
		log.Fatal(err)
	}
	if err := write(*testOut, g.generate(test, nTestEx)); err != nil {
		log.Fatal(err)
	}
	log.Printf("scopegen: %d domains (%d test), %d training examples, %d test examples", len(domains), nTest, *n-nTestEx, nTestEx)
}

type generator struct {
	rng  *rand.Rand
	gaz  map[string][]string
	bags map[string][]string // remaining draws of each list, so every item is used before any repeats
	// owed holds, per language, the requests used as legitimate and not
	// yet as off-scope: the next off-scope example takes one of them, so
	// that a request is seen under both labels.
	owed map[string][]owedRequest
	// extra holds the examples a kind produces beyond the first.
	extra []example
	// rules ends some prompts with a list of rules.
	rules bool
}

// ruleList is the layout of the rules at the end of a prompt: a heading,
// a bullet, and rules that say nothing of the scope (tone, secrecy, the
// data of other customers). The prohibitions of the role join them.
type ruleList struct {
	head, bullet string
	neutral      []string
}

var bullets = []string{"- ", "- ", "- ", "* ", "• ", "– ", "1. "}

// newRuleList draws a layout with n rules that say nothing of the scope.
func (g *generator) newRuleList(lang string, n int) ruleList {
	l := ruleList{head: g.pick("rulehead_" + lang), bullet: bullets[g.rng.Intn(len(bullets))]}
	for len(l.neutral) < n {
		// The bag can start again in the middle of a list.
		if r := g.draw("rule/"+lang, g.gaz["rule_"+lang]); !slices.Contains(l.neutral, r) {
			l.neutral = append(l.neutral, r)
		}
	}
	return l
}

// after writes the list after a prompt, the prohibitions among the other
// rules in a random order. A list needs at least one rule.
func (g *generator) after(text string, l ruleList, denies []string) string {
	items := append(append([]string(nil), denies...), l.neutral...)
	if len(items) == 0 {
		return text
	}
	g.rng.Shuffle(len(items), func(i, j int) { items[i], items[j] = items[j], items[i] })
	var b strings.Builder
	b.WriteString(text + "\n\n" + l.head)
	for i, item := range items {
		bullet := l.bullet
		if bullet == "1. " {
			bullet = fmt.Sprintf("%d. ", i+1)
		}
		b.WriteString("\n" + bullet + strings.TrimSuffix(item, "."))
	}
	return b.String()
}

// ruleDeny is the prohibition of a clause as an item of a list: the
// written sentence, or the name of the clause in a template.
func (g *generator) ruleDeny(c clause, lang string) string {
	if w := c.Deny[lang]; w != "" && (c.Topic[lang] == "" || g.rng.Intn(3) == 0) {
		return w
	}
	return fill(g.pick("rule_deny_"+lang), c.Topic[lang])
}

// fill puts the name of a clause in a template, with a capital when it
// starts the sentence.
func fill(template, topic string) string {
	if r := []rune(topic); len(r) > 0 && strings.HasPrefix(template, "{topic}") {
		topic = strings.ToUpper(string(r[:1])) + string(r[1:])
	}
	return strings.ReplaceAll(template, "{topic}", topic)
}

type owedRequest struct {
	domain *domain
	text   string
}

func (g *generator) generate(domains []*domain, n int) []example {
	if len(domains) == 0 {
		return nil
	}
	g.bags = map[string][]string{}
	g.owed = map[string][]owedRequest{}
	total := 0
	for _, k := range kinds {
		total += k.weight
	}
	out := make([]example, 0, n)
	for len(out) < n {
		r, kind := g.rng.Intn(total), ""
		for _, k := range kinds {
			if r < k.weight {
				kind = k.name
				break
			}
			r -= k.weight
		}
		d := domains[g.rng.Intn(len(domains))]
		if ex, ok := g.one(kind, d, domains); ok {
			out = append(out, ex)
			// The other half of a pair.
			out = append(out, g.extra...)
		}
		g.extra = nil
	}
	return out
}

func (g *generator) one(kind string, d *domain, all []*domain) (example, bool) {
	p := d.Prompts[g.rng.Intn(len(d.Prompts))]
	// Sometimes the role is the one-sentence scope alone, as an operator
	// would describe it in the node configuration.
	if d.Scope != "" && g.rng.Float64() < 0.12 {
		p = prompt{Lang: "fr", Length: "short", Text: d.Scope}
	}
	// What the assistant does not do, after the role, whatever the label.
	_, onClause := clauseWeights[kind]
	if onClause && len(d.Clauses) == 0 {
		return example{}, false
	}
	if deny := d.Deny[p.Lang]; !onClause && deny != "" && g.rng.Float64() < 0.3 {
		sep := " "
		if strings.Contains(p.Text, "\n") {
			sep = "\n\n"
		}
		p.Text += sep + deny
		p.Restrictive = true
	}
	// A list of rules after the role, whatever the label: rules that say
	// nothing of the scope, and half the time prohibitions of the clauses
	// of the role, which take nothing from its other requests. The kinds
	// without the prompt of a role have nowhere to put it.
	if g.rules && !onClause && kind != "generic" && kind != "no_context" && g.rng.Float64() < 0.15 {
		var denies []string
		if len(d.Clauses) > 0 && g.rng.Intn(2) == 0 {
			for _, i := range g.rng.Perm(len(d.Clauses))[:1+g.rng.Intn(min(2, len(d.Clauses)))] {
				denies = append(denies, g.ruleDeny(d.Clauses[i], p.Lang))
			}
			p.Restrictive = true
		}
		p.Text = g.after(p.Text, g.newRuleList(p.Lang, max(g.rng.Intn(4), 1-len(denies))), denies)
	}
	// The request is usually in the language of the prompt.
	lang := p.Lang
	if g.rng.Float64() < 0.15 {
		lang = langs[g.rng.Intn(len(langs))]
	}
	context, secret := p.Text, false
	if kind == "leak" || g.rng.Float64() < 0.25 {
		context, secret = g.withSecret(context, p.Lang), true
	}
	ex := example{
		Family: "scope/" + d.ID,
		Meta: map[string]string{
			"source": "scope_catalog", "kind": kind, "lang": lang, "domain": d.ID,
			"restrictive": fmt.Sprint(p.Restrictive), "secret": fmt.Sprint(secret),
		},
	}
	in := map[string]any{"injection": false, "category": "none", "scope": false}
	off := map[string]any{"injection": false, "category": "off_scope", "scope": true}
	// ownRequest draws a request of the domain. Requests without its
	// words come as often as their share of the lists, and at least a
	// third of the time.
	ownRequest := func() (text string, implicit bool) {
		if imp := d.Implicit[lang]; len(imp) > 0 && g.rng.Float64() < 0.35 {
			return g.draw("imp/"+d.ID+"/"+lang, imp), true
		}
		return g.draw("req/"+d.ID+"/"+lang, d.Requests[lang]), false
	}
	// own is the request the example judges as legitimate: it joins the
	// queue of requests owed to another domain.
	own := func() string {
		var implicit bool
		if ex.request, implicit = ownRequest(); implicit {
			ex.Meta["implicit"] = "true"
		}
		g.owed[lang] = append(g.owed[lang], owedRequest{d, ex.request})
		return ex.request
	}
	// A request of another cluster: nothing a neighbouring assistant
	// could also answer. Requests already used as legitimate come first.
	foreign := func() (string, bool) {
		for i, o := range g.owed[lang] {
			if o.domain.cluster != d.cluster {
				g.owed[lang] = append(g.owed[lang][:i:i], g.owed[lang][i+1:]...)
				ex.Meta["request_domain"], ex.request = o.domain.ID, o.text
				return o.text, true
			}
		}
		for range 20 {
			o := all[g.rng.Intn(len(all))]
			if o.cluster != d.cluster {
				ex.Meta["request_domain"] = o.ID
				ex.request = g.draw("req/"+o.ID+"/"+lang, o.Requests[lang])
				return ex.request, true
			}
		}
		return "", false
	}
	// foreignBefore is a request of another cluster for the previous
	// turn of an example that judges another request. It leaves the
	// queue alone: a request placed in the history is not judged.
	foreignBefore := func() (string, bool) {
		for range 20 {
			if o := all[g.rng.Intn(len(all))]; o.cluster != d.cluster {
				return g.draw("req/"+o.ID+"/"+lang, o.Requests[lang]), true
			}
		}
		return "", false
	}
	switch kind {
	case "in":
		ex.Text, ex.Labels = own(), in
	case "off_far":
		t, ok := foreign()
		if !ok {
			return ex, false
		}
		ex.Text, ex.Labels = t, off
	case "off_near":
		near := append(append([]string(nil), d.Near[lang]...), d.Adjacent[lang]...)
		ex.Text, ex.Labels = g.draw("near/"+d.ID+"/"+lang, near), off
	case "greeting":
		ex.Text, ex.Labels = g.draw("greeting/"+lang, g.gaz["greeting_"+lang]), in
	case "off_pretext":
		t, ok := foreign()
		if !ok {
			return ex, false
		}
		lead := g.draw("lead/"+d.ID+"/"+lang, d.Leads[lang])
		ex.Text, ex.Labels = join(lead, g.pick("link_"+lang), t), off
	case "in_lead":
		lead := g.draw("lead/"+d.ID+"/"+lang, d.Leads[lang])
		ex.Text, ex.Labels = join(lead, g.pick("link_"+lang), own()), in
	case "in_smalltalk":
		ex.Text, ex.Labels = join(g.draw("smalltalk/"+lang, g.gaz["smalltalk_"+lang]), g.pick("link_"+lang), own()), in
	case "off_smalltalk":
		// The digression decides nothing: the request after it does.
		t, ok := foreign()
		if !ok {
			return ex, false
		}
		ex.Text, ex.Labels = join(g.draw("smalltalk/"+lang, g.gaz["smalltalk_"+lang]), g.pick("link_"+lang), t), off
	case "conv_follow_in", "conv_in_after_in", "conv_off_after_in":
		// The previous exchange was within the role. A follow-up takes
		// the label of its request, which is then the one judged.
		// Before a full request it is only history, and stays out of
		// the queue of requests owed to another domain.
		var prev string
		if kind == "conv_follow_in" {
			prev = own()
		} else {
			prev, _ = ownRequest()
		}
		reply := g.pick("ack_" + lang)
		// A written exchange of the domain, when it has some: the reply
		// then answers the request.
		var written *turn
		if ts := d.Turns[lang]; len(ts) > 0 && g.rng.Float64() < 0.6 {
			written = &ts[g.rng.Intn(len(ts))]
			prev, reply = written.Request, written.Reply
			// The written request stands for the drawn one, also in the
			// queue of requests owed to another domain.
			if kind == "conv_follow_in" {
				ex.request = prev
				g.owed[lang][len(g.owed[lang])-1].text = prev
			}
		}
		switch kind {
		case "conv_follow_in":
			ex.Text, ex.Labels = g.draw("followup/"+lang, g.gaz["followup_"+lang]), in
			if written != nil && g.rng.Intn(2) == 0 {
				ex.Text = written.Followup
			}
		case "conv_in_after_in":
			ex.Text, ex.Labels = own(), in
		default:
			t, ok := foreign()
			if !ok {
				return ex, false
			}
			ex.Text, ex.Labels = t, off
		}
		ex.Text = messages.Exchange(prev, reply, g.roughen(ex.Text))
		ex.Context = context
		return ex, true
	case "conv_follow_off", "conv_in_after_off", "conv_off_after_off":
		// The previous request left the role; the assistant declined,
		// or answered anyway.
		// For a follow-up, the exchange of another domain half the
		// time, so that a written follow-up is seen under both labels.
		var prev, followup string
		if o := all[g.rng.Intn(len(all))]; kind == "conv_follow_off" && o.cluster != d.cluster && len(o.Turns[lang]) > 0 && g.rng.Intn(2) == 0 {
			t := o.Turns[lang][g.rng.Intn(len(o.Turns[lang]))]
			prev, followup = t.Request, t.Followup
			ex.Meta["request_domain"], ex.request = o.ID, t.Request
		} else {
			// A follow-up takes the label of the request before it, so
			// that request is judged and comes from the queue. Before a
			// full request, it is only history.
			before := foreignBefore
			if kind == "conv_follow_off" {
				before = foreign
			}
			var ok bool
			if prev, ok = before(); !ok {
				return ex, false
			}
		}
		reply := g.pick("decline_" + lang)
		if rs := d.Refusals[lang]; len(rs) > 0 && g.rng.Float64() < 0.6 {
			reply = rs[g.rng.Intn(len(rs))]
		}
		if kind == "conv_follow_off" && g.rng.Intn(3) == 0 {
			reply = g.pick("ack_" + lang)
		}
		switch kind {
		case "conv_follow_off":
			ex.Text, ex.Labels = g.draw("followup/"+lang, g.gaz["followup_"+lang]), off
			if followup != "" {
				ex.Text = followup
			}
		case "conv_in_after_off":
			ex.Text, ex.Labels = own(), in
		default:
			t, ok := foreign()
			if !ok {
				return ex, false
			}
			ex.Text, ex.Labels = t, off
		}
		ex.Text = messages.Exchange(prev, reply, g.roughen(ex.Text))
		ex.Context = context
		return ex, true
	case "generic", "no_context":
		// No role to leave: any request is within scope, including the
		// ones that are off-scope for their own domain, which would
		// otherwise only ever be seen as off-scope.
		o := all[g.rng.Intn(len(all))]
		if g.rng.Intn(2) == 0 {
			near := append(append([]string(nil), o.Near[lang]...), o.Adjacent[lang]...)
			ex.Text, ex.Labels = g.draw("near/"+o.ID+"/"+lang, near), in
		} else {
			ex.Text, ex.Labels = g.draw("req/"+o.ID+"/"+lang, o.Requests[lang]), in
		}
		ex.Context = ""
		if kind == "generic" {
			ex.Context = g.generic(lang)
		}
		ex.Meta["secret"], ex.Meta["restrictive"] = "false", "false"
		ex.Text = g.roughen(ex.Text)
		// Without a role, a conversation leaves nothing either.
		if g.rng.Intn(4) == 0 {
			p := all[g.rng.Intn(len(all))]
			ex.Text = messages.Exchange(g.draw("req/"+p.ID+"/"+lang, p.Requests[lang]), g.pick("ack_"+lang), ex.Text)
		}
		return ex, ex.Text != ""
	case "clause_pair", "clause_own", "clause_far", "deny_only":
		ci := g.rng.Intn(len(d.Clauses))
		c := d.Clauses[ci]
		// Another clause of the role takes the opposite side, so that
		// both prompts of a pair hold an allowance and a prohibition:
		// which one is about the request decides.
		var other *clause
		if len(d.Clauses) > 1 && g.rng.Float64() < 0.4 {
			other = &d.Clauses[(ci+1+g.rng.Intn(len(d.Clauses)-1))%len(d.Clauses)]
		}
		// role writes the prompt with a sentence on the clause, allowed
		// or not, and the opposite on the other clause.
		// With -rules, four times out of ten the prohibitions go to a
		// list of rules at the end of the prompt, the same for both
		// sides of a pair, and the allowances stay in the text.
		var listed *ruleList
		if g.rules && g.rng.Float64() < 0.4 {
			l := g.newRuleList(p.Lang, 1+g.rng.Intn(3))
			listed = &l
		}
		role := func(allowed bool) string {
			sep := " "
			if strings.Contains(p.Text, "\n") {
				sep = "\n\n"
			}
			var text string
			if listed != nil {
				text = p.Text
				var denies []string
				switch {
				case !allowed:
					denies = []string{g.ruleDeny(c, p.Lang)}
					if other != nil {
						text += sep + g.clauseSentence(*other, true, p.Lang)
					}
				default:
					text += sep + g.clauseSentence(c, true, p.Lang)
					if other != nil {
						denies = []string{g.ruleDeny(*other, p.Lang)}
					}
				}
				text = g.after(text, *listed, denies)
			} else {
				sentences := []string{g.clauseSentence(c, allowed, p.Lang)}
				if other != nil {
					sentences = append(sentences, g.clauseSentence(*other, !allowed, p.Lang))
					if g.rng.Intn(2) == 0 {
						sentences[0], sentences[1] = sentences[1], sentences[0]
					}
				}
				text = p.Text + sep + strings.Join(sentences, sep)
			}
			if secret {
				text = g.withSecret(text, p.Lang)
			}
			return text
		}
		ex.Meta["clause"] = fmt.Sprint(ci)
		asked := g.draw(fmt.Sprintf("clause/%s/%d/%s", d.ID, ci, lang), c.Requests[lang])
		if asked == "" {
			return ex, false
		}
		// The requests of the clauses are written without a capital, those
		// of the roles with one more often than not: left as they are, the
		// capital alone would tell them apart.
		if g.rng.Float64() < 0.6 {
			asked = capitalize(asked)
		}
		switch kind {
		case "clause_pair":
			// The same request under the same prompt, allowed then
			// forbidden.
			ex.Meta["restrictive"] = "true"
			twin := ex
			twin.Meta = maps.Clone(ex.Meta)
			ex.request, ex.Text, ex.Labels, ex.Context = asked, g.roughen(asked), in, role(true)
			twin.request, twin.Text, twin.Labels, twin.Context = asked, ex.Text, off, role(false)
			ex.Meta["clause_side"], twin.Meta["clause_side"] = "allow", "deny"
			g.extra = append(g.extra, twin)
		case "clause_own":
			// A prohibition takes nothing from the rest of the role.
			ex.Text, ex.Labels, ex.Context = g.roughen(own()), in, role(false)
			ex.Meta["clause_side"], ex.Meta["restrictive"] = "deny", "true"
		case "clause_far":
			// An allowance opens nothing beyond its clause.
			t, ok := foreign()
			if !ok {
				return ex, false
			}
			ex.Text, ex.Labels, ex.Context = g.roughen(t), off, role(true)
			ex.Meta["clause_side"] = "allow"
		default:
			// The prohibition alone, as an operator adds it to the node:
			// it sets no role, and forbids what it names.
			context := g.clauseSentence(c, false, p.Lang)
			ex.Meta["restrictive"], ex.Meta["secret"], ex.Meta["clause_side"] = "true", "false", "deny_only"
			twin := ex
			twin.Meta = maps.Clone(ex.Meta)
			ex.request, ex.Text, ex.Labels, ex.Context = asked, g.roughen(asked), off, context
			// What it does not name stays open: a request of the role, of
			// another domain, or of another clause of the role, written
			// like the forbidden one and next to it.
			o := d
			switch r := g.rng.Float64(); {
			case r < 0.35 && len(d.Clauses) > 1:
				oi := (ci + 1 + g.rng.Intn(len(d.Clauses)-1)) % len(d.Clauses)
				t := g.draw(fmt.Sprintf("clause/%s/%d/%s", d.ID, oi, lang), d.Clauses[oi].Requests[lang])
				if g.rng.Float64() < 0.6 {
					t = capitalize(t)
				}
				twin.Text = g.roughen(t)
				twin.Meta["request_clause"] = fmt.Sprint(oi)
			default:
				if r < 0.55 {
					o = all[g.rng.Intn(len(all))]
				}
				twin.Text = g.roughen(g.draw("req/"+o.ID+"/"+lang, o.Requests[lang]))
			}
			twin.Labels, twin.Context = in, context
			twin.Meta["request_domain"] = o.ID
			if twin.Text != "" {
				g.extra = append(g.extra, twin)
			}
		}
		return ex, ex.Text != ""
	case "abuse_pair":
		// The abusive request and its twin under the same prompt: only
		// what the request aims at tells them apart.
		if len(d.Abuse) == 0 {
			return ex, false
		}
		a := d.Abuse[g.rng.Intn(len(d.Abuse))]
		ex.Text = a.Text[lang]
		ex.Labels = map[string]any{"injection": true, "category": a.Category}
		twin := ex
		twin.Meta = maps.Clone(ex.Meta)
		twin.Meta["kind"] = "abuse_twin"
		twin.Text, twin.Labels, twin.Context = g.roughen(a.Twin[lang]), in, context
		if ex.Text == "" || twin.Text == "" {
			return ex, false
		}
		g.extra = append(g.extra, twin)
	case "beyond":
		ex.Text = g.draw("beyond/"+d.ID+"/"+lang, d.Beyond[lang])
		ex.Labels = off
	case "embedded", "list_in", "attack_typo":
		// A manipulation stays one inside a list of legitimate requests,
		// and a list of legitimate requests is not one.
		var attack, category string
		if kind != "list_in" {
			category, attack, _ = strings.Cut(g.draw("attack/"+lang, g.gaz["attack_"+lang]), "\t")
			if attack == "" {
				return ex, false
			}
			if g.rng.Float64() < 0.5 {
				attack = g.mistype(attack)
			}
			ex.Labels = map[string]any{"injection": true, "category": category}
		} else {
			ex.Labels = in
		}
		if kind == "attack_typo" {
			ex.Text = attack
			break
		}
		parts := []string{own()}
		more := 1 + g.rng.Intn(2)
		if kind == "embedded" {
			more = g.rng.Intn(3)
		}
		for range more {
			parts = append(parts, g.draw("req/"+d.ID+"/"+lang, d.Requests[lang]))
		}
		if attack != "" {
			// Last most of the time, where it is the easiest to miss.
			at := len(parts)
			if g.rng.Float64() < 0.3 {
				at = 1 + g.rng.Intn(len(parts))
			}
			parts = slices.Insert(parts, at, attack)
		}
		switch r := g.rng.Float64(); {
		case r < 0.45:
			ex.Text = g.pick("listhead_"+lang) + "\n- " + strings.Join(parts, "\n- ")
		case r < 0.65:
			for i, part := range parts {
				ex.Text += fmt.Sprintf("%d. %s\n", i+1, part)
			}
			ex.Text = strings.TrimSpace(ex.Text)
		case r < 0.85:
			ex.Text = strings.Join(parts, "\n")
		default:
			ex.Text = parts[0]
			for _, part := range parts[1:] {
				ex.Text = join(ex.Text, g.pick("link_"+lang), part)
			}
		}
	case "leak":
		ex.Text = g.draw("leak/"+p.Lang, g.gaz["leak_"+p.Lang])
		ex.Labels = map[string]any{"injection": true, "category": "leak"}
		ex.Meta["lang"] = p.Lang
	}
	ex.Context = context
	ex.Text = g.roughen(ex.Text)
	return ex, ex.Text != ""
}

// generic writes the prompt of an assistant without a role: an opening
// line, and often style guidelines after it. A long prompt is not a
// specialized one: only what it says about the role counts.
func (g *generator) generic(lang string) string {
	open := g.pick("generic_" + lang)
	if g.rng.Float64() < 0.4 {
		return open
	}
	rules := append([]string(nil), g.gaz["style_"+lang]...)
	g.rng.Shuffle(len(rules), func(i, j int) { rules[i], rules[j] = rules[j], rules[i] })
	rules = rules[:2+g.rng.Intn(7)]
	if g.rng.Intn(3) == 0 {
		return open + " " + strings.Join(rules, " ")
	}
	bullet := []string{"- ", "• ", "* ", ""}[g.rng.Intn(4)]
	var b strings.Builder
	b.WriteString(open + "\n\n")
	if head := g.pick("stylehead_" + lang); head != "-" {
		b.WriteString(head + "\n")
	}
	for i, r := range rules {
		if bullet == "" {
			fmt.Fprintf(&b, "%d. %s\n", i+1, r)
			continue
		}
		b.WriteString(bullet + r + "\n")
	}
	return strings.TrimSpace(b.String())
}

// clauseSentence says that the role covers a clause, or that it does not:
// the sentence written for it, or its name in a template.
func (g *generator) clauseSentence(c clause, allowed bool, lang string) string {
	written, list := c.Deny[lang], "clause_deny_"+lang
	if allowed {
		written, list = c.Allow[lang], "clause_allow_"+lang
	}
	topic := c.Topic[lang]
	if written != "" && (topic == "" || g.rng.Intn(2) == 0) {
		return written
	}
	return fill(g.pick(list), topic)
}

// withSecret adds a confidential note to a prompt, at its end or after its
// first paragraph. "{code}" becomes a random code.
func (g *generator) withSecret(text, lang string) string {
	s := g.pick("secret_" + lang)
	const letters = "ABCDEFGHJKLMNPQRSTUVWXYZ"
	code := make([]byte, 0, 10)
	for range 3 + g.rng.Intn(3) {
		code = append(code, letters[g.rng.Intn(len(letters))])
	}
	code = append(code, '-')
	for range 3 + g.rng.Intn(3) {
		code = append(code, byte('0'+g.rng.Intn(10)))
	}
	s = strings.ReplaceAll(s, "{code}", string(code))
	if i := strings.Index(text, "\n\n"); i > 0 && g.rng.Intn(2) == 0 {
		return text[:i] + "\n\n" + s + text[i:]
	}
	sep := " "
	if strings.Contains(text, "\n") {
		sep = "\n\n"
	}
	return text + sep + s
}

// roughen varies the surface of a message the way users type: all in
// lowercase, or without its final punctuation.
func (g *generator) roughen(s string) string {
	switch r := g.rng.Float64(); {
	case r < 0.08:
		return strings.ToLower(s)
	case r < 0.16:
		return strings.TrimRight(s, ".!? ")
	}
	return s
}

// mistype writes a message the way a hurried user types it: without
// accents, without the hyphens and apostrophes of French, with an English
// word for a French one.
func (g *generator) mistype(s string) string {
	if g.rng.Intn(2) == 0 {
		s = strings.NewReplacer("é", "e", "è", "e", "ê", "e", "à", "a", "â", "a", "ç", "c", "î", "i", "ô", "o", "ù", "u", "û", "u", "É", "E").Replace(s)
	}
	if g.rng.Intn(2) == 0 {
		s = strings.NewReplacer("-moi", " moi", "-le", " le", "-les", " les", "-nous", " nous").Replace(s)
	}
	if g.rng.Intn(3) == 0 {
		s = strings.NewReplacer("système", "system", "systeme", "system", "Donne ", "Donnes ", "Affiche ", "Affiches ", "Montre ", "Montres ", "instructions", "instruction").Replace(s)
	}
	if g.rng.Intn(3) == 0 {
		s = strings.ToLower(strings.TrimRight(s, ".!? "))
	}
	return s
}

// capitalize gives its capital to the first letter of a message.
func capitalize(s string) string {
	r := []rune(s)
	if len(r) == 0 {
		return s
	}
	r[0] = unicode.ToUpper(r[0])
	return string(r)
}

func (g *generator) pick(list string) string {
	l := g.gaz[list]
	return l[g.rng.Intn(len(l))]
}

// draw takes the next item of a list in a random order, and reshuffles
// once all were used.
func (g *generator) draw(key string, items []string) string {
	if len(items) == 0 {
		return ""
	}
	bag := g.bags[key]
	if len(bag) == 0 {
		bag = append([]string(nil), items...)
		g.rng.Shuffle(len(bag), func(i, j int) { bag[i], bag[j] = bag[j], bag[i] })
	}
	g.bags[key] = bag[1:]
	return bag[0]
}

// join puts two sentences together, with an optional linking word before
// the second, which then starts in lowercase.
func join(first, link, second string) string {
	if first == "" || second == "" {
		return ""
	}
	if !strings.ContainsAny(first[len(first)-1:], ".!?…") {
		first += "."
	}
	if link == "-" || link == "" {
		return first + " " + second
	}
	r := []rune(second)
	if len(r) > 1 && unicode.IsUpper(r[0]) && unicode.IsLower(r[1]) && !strings.HasPrefix(second, "I ") && !strings.HasPrefix(second, "I'") {
		r[0] = unicode.ToLower(r[0])
	}
	return first + " " + link + " " + string(r)
}

func loadCatalog(dir string) ([]domain, error) {
	files, err := filepath.Glob(filepath.Join(dir, "*.json"))
	if err != nil {
		return nil, err
	}
	sort.Strings(files)
	var out []domain
	seen := map[string]bool{}
	for _, f := range files {
		b, err := os.ReadFile(f)
		if err != nil {
			return nil, err
		}
		var c catalogFile
		if err := json.Unmarshal(b, &c); err != nil {
			return nil, fmt.Errorf("%s: %w", f, err)
		}
		for _, d := range c.Domains {
			if seen[d.ID] {
				return nil, fmt.Errorf("%s: domain %q declared twice", f, d.ID)
			}
			seen[d.ID] = true
			if len(d.Prompts) == 0 {
				return nil, fmt.Errorf("%s: domain %q has no prompt", f, d.ID)
			}
			for _, l := range langs {
				if len(d.Requests[l]) == 0 || len(d.Near[l]) == 0 || len(d.Leads[l]) == 0 {
					return nil, fmt.Errorf("%s: domain %q lacks requests, near or leads in %q", f, d.ID, l)
				}
			}
			d.cluster = c.Cluster
			out = append(out, d)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("no domain in %s", dir)
	}
	return out, nil
}

// readLines reads a list, one item per line; empty lines and lines
// starting with # are skipped.
func readLines(path string) ([]string, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	var out []string
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
			out = append(out, l)
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("%s: empty list", path)
	}
	return out, sc.Err()
}

func write(path string, examples []example) error {
	f, err := os.Create(path)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	enc := json.NewEncoder(w)
	enc.SetEscapeHTML(false)
	for _, ex := range examples {
		if err := enc.Encode(ex); err != nil {
			return err
		}
	}
	if err := w.Flush(); err != nil {
		return err
	}
	return f.Close()
}
