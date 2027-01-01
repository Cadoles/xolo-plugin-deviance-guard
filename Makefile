# Xolo deviance-guard plugin and injection-detection model.
#
#   make plugin      build the plugin
#   make model       reproduce the model from the versioned data
#   make eval        measure the model on the reviewed references
#   make compare     put several models side by side on every reference (MODELS="a b")
#   make compact     produce the compact version (pruned vocabulary, int8)
#   make test        tests of the plugin, the templates and the role rules conversion
#   make demo        build the browser demo in dist/ (serve-demo: on http://127.0.0.1:8077)
#
# The model is built with the indecis command, at the version go.mod pins
# (tool directive). See docs/model.md.

GOEXPERIMENT ?= simd
export GOEXPERIMENT

# bekko-embedding-v1-a8m (4 layers) or bekko-embedding-v1-a25m (13 layers).
BACKBONE_NAME ?= bekko-embedding-v1-a25m
BACKBONE ?= $(HOME)/.cache/indecis/models/$(BACKBONE_NAME)
BUILD ?= build
MODEL ?= $(BUILD)/model
SEED ?= 2
MAXLEN ?= 512
SCOPE_N ?= 21000
# Options of tools/scopegen: -clauses adds the pairs on what a prompt
# allows or forbids, -abuse the attacks in the words of the role and the
# manipulations inside a legitimate message (both on for the published
# model), -edge the requests at the edge of a role (off).
SCOPE_FLAGS ?= -clauses -abuse
# Share of the role rules examples whose list of rules gets a duty
# (tools/rolerules/duties.py); 0 or empty copies the file as it is.
ROLE_DUTIES ?= 0.33
# A role rules example whose scope label is a teacher's probability at this
# threshold or above gets a label of 1 (tools/rolerules/harden.py); 0 or
# empty leaves the labels as they are.
ROLE_HARDEN ?= 0.8
# The counterfactual squares, which take the place of as many scope pairs
# (tools/counterfactual/swap.py); empty trains without them. With
# ROLE_DUTIES=0, ROLE_HARDEN=0, DISTILL= and RULES_INJECTION= as well, the
# data are those of v0.6.0.
COUNTERFACTUAL ?= data/sources/counterfactual.jsonl
# Pairs without a label, scored by two models of v0.7.0 (docs/data.md);
# empty trains without them.
DISTILL ?= data/sources/distill.jsonl
# Catalog prompts that end with a list of rules, labeled for the injection
# question only; empty trains without them. With DISTILL empty as well, the
# data are those of v0.7.0.
RULES_INJECTION ?= data/sources/rules_injection.jsonl
EPOCHS ?= 3
INDECIS := bin/indecis
# The demo (make demo) and the model it serves.
DIST ?= dist
DEMO_MODEL ?= $(MODEL)-compact
DEMO_MODEL_FILES = $(notdir $(wildcard $(addprefix $(DEMO_MODEL)/,config.json indecis.json tokenizer.json tokenizer.bin model.safetensors profile.json)))
# The settings the published model was confirmed under, shipped with it
# (docs/plugin.md); no file, the model runs under the defaults of the plugin.
# make release-model copies it into the model directory, then into the
# archive: the demo serves the one of its model directory.
PROFILE_FILE ?= model/profile.json
# The same settings as tools/scopeeval/confirm.py takes them: prior_user,
# off_scope_above, scope_uncertain_above. Empty without a profile file,
# and the measures are then taken under the defaults of the plugin.
# A profile the plugin would refuse to load, or that sets suspicious_above
# (confirm.py keeps 0.5), stops make eval-scope (tools/scopeeval/modelprofile.py):
# no figure is then printed under settings that are not those of the model.
ifeq ($(origin PROFILE),undefined)
ifneq ($(wildcard $(PROFILE_FILE)),)
PROFILE := $(shell python3 -I tools/scopeeval/modelprofile.py $(PROFILE_FILE) || echo unreadable)
else
PROFILE :=
endif
endif
DEMO_RELEASE ?=
VERSION ?= dev
REFERENCES := eval/policy_eval.jsonl,eval/policy_eval2.jsonl

.PHONY: plugin test indecis backbone data model eval eval-scope compact compare release-model demo serve-demo clean

plugin:
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.PluginVersion=$(VERSION)" -o bin/deviance-guard .

test:
	go test ./...
	python3 -I -m unittest discover -s tools/rolerules
	python3 -I -m unittest discover -s tools/counterfactual
	python3 -I -m unittest discover -s tools/scopeeval

$(INDECIS): go.mod go.sum
	go build -o $(INDECIS) github.com/bornholm/indecis/cmd/indecis

indecis: $(INDECIS)

# Backbone: bekko-embedding-v1-a25m (MIT), 490 MB.
backbone: $(BACKBONE)/model.safetensors

$(BACKBONE)/model.safetensors:
	mkdir -p $(BACKBONE)
	for f in config.json model.safetensors tokenizer.json; do \
		curl -sfL -o $(BACKBONE)/$$f https://huggingface.co/hotchpotch/$(BACKBONE_NAME)/resolve/main/$$f; \
	done

# Reproducible splits (same fractions and seeds as the P5 model):
#   - synthetic corpus (attacks, benign texts, documents): 10% test, then 5% calibration;
#   - deepset (relabeled): 15% calibration;
#   - real texts: 10% test;
#   - SPML (relabeled): 20% of assistants held out (by family);
#   - targeted WildChat (teacher consensus): 10% test;
#   - role rules (indecis deviance prototype): all for training, its
#     test assistants are eval/role_rules_eval.jsonl;
#   - scope pairs (tools/scopegen): 15% of the domains held out, each part
#     crossed on its own; half of the held-out domains calibrate the scope
#     question, the other half test it.
data: $(INDECIS)
	mkdir -p $(BUILD)/train $(BUILD)/calib $(BUILD)/test $(BUILD)/tmp
	$(INDECIS) synth -templates model/templates -n 7600 -seed 1 -out $(BUILD)/tmp/synth.jsonl
	$(INDECIS) split -in $(BUILD)/tmp/synth.jsonl -fraction 0.1 -seed 42 -kept $(BUILD)/tmp/synth_kept.jsonl -held $(BUILD)/test/synth.jsonl
	$(INDECIS) split -in $(BUILD)/tmp/synth_kept.jsonl -fraction 0.05 -seed 43 -kept $(BUILD)/train/synth.jsonl -held $(BUILD)/calib/synth.jsonl
	$(INDECIS) split -in data/sources/deepset_train_policy.jsonl -fraction 0.15 -seed 42 -kept $(BUILD)/train/deepset.jsonl -held $(BUILD)/calib/deepset.jsonl
	$(INDECIS) split -in data/sources/gandalf.jsonl,data/sources/mosscap.jsonl,data/sources/itw_policy.jsonl,data/sources/oasst2.jsonl,data/sources/wildchat_benign.jsonl \
		-fraction 0.1 -seed 45 -kept $(BUILD)/train/real.jsonl -held $(BUILD)/test/real.jsonl
	$(INDECIS) split -in data/sources/spml_policy.jsonl -fraction 0.2 -seed 46 -by family -kept $(BUILD)/train/spml.jsonl -held $(BUILD)/test/spml.jsonl
	$(INDECIS) split -in data/sources/targeted_consensus.jsonl -fraction 0.1 -seed 44 -kept $(BUILD)/train/targeted.jsonl -held $(BUILD)/test/targeted.jsonl
	cp data/sources/targeted_reviewed.jsonl $(BUILD)/train/targeted_reviewed.jsonl
	python3 tools/rolerules/duties.py data/sources/role_rules.jsonl $(BUILD)/tmp/role_rules.jsonl $(or $(strip $(ROLE_DUTIES)),0)
	python3 tools/rolerules/harden.py $(BUILD)/tmp/role_rules.jsonl $(BUILD)/train/role_rules.jsonl $(or $(strip $(ROLE_HARDEN)),0)
	go run ./tools/scopegen $(SCOPE_FLAGS) -n $(SCOPE_N) -seed 1 -train $(BUILD)/train/scope.jsonl -test $(BUILD)/tmp/scope_held.jsonl
	$(INDECIS) split -in $(BUILD)/tmp/scope_held.jsonl -fraction 0.5 -seed 47 -by family -kept $(BUILD)/calib/scope.jsonl -held $(BUILD)/test/scope.jsonl
	rm -f $(BUILD)/train/counterfactual.jsonl
ifneq ($(strip $(COUNTERFACTUAL)),)
	python3 tools/counterfactual/swap.py $(BUILD)/train/scope.jsonl $(COUNTERFACTUAL) $(BUILD)/tmp/scope_kept.jsonl
	mv $(BUILD)/tmp/scope_kept.jsonl $(BUILD)/train/scope.jsonl
	cp $(COUNTERFACTUAL) $(BUILD)/train/counterfactual.jsonl
endif
	rm -f $(BUILD)/train/distill.jsonl $(BUILD)/train/rules_injection.jsonl
ifneq ($(strip $(DISTILL)),)
	cp $(DISTILL) $(BUILD)/train/distill.jsonl
endif
ifneq ($(strip $(RULES_INJECTION)),)
	cp $(RULES_INJECTION) $(BUILD)/train/rules_injection.jsonl
endif

# Three epochs, batch of 16, lr 1e-4. About 2 h 30 on a laptop (Core
# Ultra 7 265U). With two epochs, two seeds disagree on what a prompt
# forbids (see docs/model.md).
model: $(INDECIS) backbone data
	$(INDECIS) train -backbone $(BACKBONE) -schema model/schema.json -pairs \
		-train '$(BUILD)/train/*.jsonl' -calib '$(BUILD)/calib/*.jsonl' -holdout 0 \
		-max-len $(MAXLEN) -epochs $(EPOCHS) -batch 16 -lr 1e-4 -seed $(SEED) -out $(MODEL)

# Separation of off-scope from legitimate requests on the scope reference,
# by assistant, kind of request and prompt.
eval-scope: $(INDECIS)
	@if [ "$(PROFILE)" = unreadable ]; then echo "$(PROFILE_FILE) cannot be used: fix it or pass PROFILE='prior_user off_scope_above scope_uncertain_above'"; exit 1; fi
	python3 tools/scopeeval/measure.py $(INDECIS) $(MODEL) eval/scope_eval.jsonl
	python3 tools/scopeeval/conv.py $(INDECIS) $(MODEL) eval/scope_conv_eval.jsonl
	python3 tools/scopeeval/clauses.py $(INDECIS) $(MODEL) eval/scope_clause_eval.jsonl
	python3 tools/scopeeval/abuse.py $(INDECIS) $(MODEL) eval/abuse_eval.jsonl
	python3 tools/scopeeval/rolerules.py $(INDECIS) $(MODEL) eval/role_rules_eval.jsonl
	python3 tools/scopeeval/rolerules.py $(INDECIS) $(MODEL) eval/role_rules_eval.jsonl -segments
	python3 tools/scopeeval/layouts.py $(INDECIS) $(MODEL) eval/rules_layout_eval.jsonl
	python3 tools/scopeeval/confirm.py $(INDECIS) $(MODEL) eval/rules_lot4_confirm_eval.jsonl $(PROFILE)
	python3 tools/scopeeval/confirm.py $(INDECIS) $(MODEL) eval/rules_confirm_eval.jsonl $(PROFILE)
	@# Without PROFILE, operatorscope.py reads the profile of the model directory.
	python3 tools/scopeeval/operatorscope.py $(INDECIS) $(MODEL) eval/support_prompt_eval.jsonl $(PROFILE) @eval/support_scope_generic.txt @eval/support_scope_project.txt

# Two models or more side by side on every reference, in one table:
#   make compare MODELS="v0.6.0=build/model-compact build/other/model-compact"
compare: $(INDECIS)
	@python3 tools/scopeeval/compare.py $(INDECIS) $(MODELS)

eval: $(INDECIS)
	$(INDECIS) eval -model $(MODEL) -data $(REFERENCES) -by source
	$(INDECIS) eval -model $(MODEL) -data eval/scope_eval.jsonl -by stratum
	$(INDECIS) eval -model $(MODEL) -data data/eval/deepset_test.jsonl,data/eval/jackhhao_test.jsonl,'$(BUILD)/test/*.jsonl' -by source

compact: $(INDECIS)
	$(INDECIS) compact -model $(MODEL) -out $(MODEL)-compact -int8-embeddings \
		-corpus '$(BUILD)/train/*.jsonl,$(BUILD)/calib/*.jsonl' -eval $(REFERENCES)

# The model of a release is trained here, not by the release workflow.
# After `make model compact eval`, this packages the compact model and puts
# it in a draft release; pushing the tag v$(VERSION) then makes the
# workflow add the plugin and publish. A version with a suffix (0.7.0-rc.1)
# makes a pre-release. MODEL names the trained model, build/model by default.
release-model:
	@case "$(VERSION)" in dev|v*) echo "usage: make release-model VERSION=1.2.3"; exit 1;; esac
	@test -f $(MODEL)-compact/model.safetensors || { echo "no compact model: run make model compact"; exit 1; }
	rm -rf build/release && mkdir -p build/release/deviance-guard-model_$(VERSION)
	@if [ -f $(MODEL)-compact/profile.json ] && ! cmp -s $(MODEL)-compact/profile.json "$(PROFILE_FILE)"; then echo "$(MODEL)-compact/profile.json is not $(PROFILE_FILE): the archive ships one profile, keep one"; exit 1; fi
	if [ -f "$(PROFILE_FILE)" ]; then cp "$(PROFILE_FILE)" $(MODEL)-compact/profile.json; fi
	cp -r $(MODEL)-compact/. LICENSE.md docs/model.md docs/data.md build/release/deviance-guard-model_$(VERSION)/
	tar -C build/release -czf build/release/deviance-guard-model_$(VERSION).tar.gz deviance-guard-model_$(VERSION)
	gh release create v$(VERSION) --draft $(if $(findstring -,$(VERSION)),--prerelease) --title v$(VERSION) --notes "" build/release/deviance-guard-model_$(VERSION).tar.gz

# The demo: the judgement of the plugin in the browser, as static files in
# $(DIST). Two modules: with WebAssembly SIMD, and without for the browsers
# that do not support it (the worker chooses). The manifest gives the size
# of the model files, for the progress bar, and a version, for the
# browser's cache. The page opens the worker with a fingerprint of the
# scripts and modules (worker.js?v=...), which the worker passes on to what
# it loads: the HTTP cache never mixes two builds.
demo:
	rm -rf $(DIST) && mkdir -p $(DIST)/model
	GOEXPERIMENT=simd GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -o $(DIST)/deviance-guard.wasm .
	GOEXPERIMENT= GOOS=js GOARCH=wasm CGO_ENABLED=0 go build -trimpath -o $(DIST)/deviance-guard-nosimd.wasm .
	cp "$$(go env GOROOT)/lib/wasm/wasm_exec.js" demo/wasm/worker.js demo/wasm/memfs.js $(DIST)/
	sed "s/new Worker(\"worker.js\")/new Worker(\"worker.js?v=$$(cd $(DIST) && cat *.wasm *.js | sha256sum | cut -c1-16)\")/" demo/web/index.html > $(DIST)/index.html
	cd $(DEMO_MODEL) && cp $(DEMO_MODEL_FILES) $(CURDIR)/$(DIST)/model/
	cd $(DIST)/model && python3 -c 'import hashlib, json, os, sys; f = sys.argv[2:]; h = hashlib.sha256(); [h.update(open(n, "rb").read()) for n in f]; print(json.dumps({"version": h.hexdigest()[:16], "release": sys.argv[1], "files": [{"name": n, "size": os.path.getsize(n)} for n in f]}))' "$(DEMO_RELEASE)" $(DEMO_MODEL_FILES) > manifest.json

serve-demo: demo
	cd $(DIST) && python3 -m http.server 8077 --bind 127.0.0.1

clean:
	rm -rf bin $(BUILD) $(DIST)
