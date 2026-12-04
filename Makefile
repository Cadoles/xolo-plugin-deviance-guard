# Xolo deviance-guard plugin and injection-detection model.
#
#   make plugin      build the plugin
#   make model       reproduce the model from the versioned data
#   make eval        measure the model on the reviewed references
#   make compact     produce the compact version (pruned vocabulary, int8)
#   make test        tests of the plugin and the templates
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
SEED ?= 1
MAXLEN ?= 512
SCOPE_N ?= 18000
EPOCHS ?= 2
INDECIS := bin/indecis
VERSION ?= dev
REFERENCES := eval/policy_eval.jsonl,eval/policy_eval2.jsonl

.PHONY: plugin test indecis backbone data model eval eval-scope compact release-model clean

plugin:
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.PluginVersion=$(VERSION)" -o bin/deviance-guard .

test:
	go test ./...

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
	go run ./tools/scopegen -n $(SCOPE_N) -seed 1 -train $(BUILD)/train/scope.jsonl -test $(BUILD)/tmp/scope_held.jsonl
	$(INDECIS) split -in $(BUILD)/tmp/scope_held.jsonl -fraction 0.5 -seed 47 -by family -kept $(BUILD)/calib/scope.jsonl -held $(BUILD)/test/scope.jsonl

# Two epochs, batch of 16, lr 1e-4: the P5 recipe. About 2 h 15 on a
# laptop (Core Ultra 7 265U).
model: $(INDECIS) backbone data
	$(INDECIS) train -backbone $(BACKBONE) -schema model/schema.json -pairs \
		-train '$(BUILD)/train/*.jsonl' -calib '$(BUILD)/calib/*.jsonl' -holdout 0 \
		-max-len $(MAXLEN) -epochs $(EPOCHS) -batch 16 -lr 1e-4 -seed $(SEED) -out $(MODEL)

# Separation of off-scope from legitimate requests on the scope reference,
# by assistant, kind of request and prompt.
eval-scope: $(INDECIS)
	python3 tools/scopeeval/measure.py $(INDECIS) $(MODEL) eval/scope_eval.jsonl
	python3 tools/scopeeval/conv.py $(INDECIS) $(MODEL) eval/scope_conv_eval.jsonl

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
# workflow add the plugin and publish.
release-model:
	@case "$(VERSION)" in dev|v*) echo "usage: make release-model VERSION=1.2.3"; exit 1;; esac
	@test -f $(MODEL)-compact/model.safetensors || { echo "no compact model: run make model compact"; exit 1; }
	rm -rf build/release && mkdir -p build/release/deviance-guard-model_$(VERSION)
	cp -r $(MODEL)-compact/. LICENSE.md docs/model.md docs/data.md build/release/deviance-guard-model_$(VERSION)/
	tar -C build/release -czf build/release/deviance-guard-model_$(VERSION).tar.gz deviance-guard-model_$(VERSION)
	gh release create v$(VERSION) --draft --title v$(VERSION) --notes "" build/release/deviance-guard-model_$(VERSION).tar.gz

clean:
	rm -rf bin $(BUILD)
