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

BACKBONE ?= $(HOME)/.cache/indecis/models/bekko-embedding-v1-a8m
BUILD ?= build
MODEL ?= $(BUILD)/model
SEED ?= 1
INDECIS := bin/indecis
VERSION ?= dev
REFERENCES := eval/policy_eval.jsonl,eval/policy_eval2.jsonl

.PHONY: plugin test indecis backbone data model eval compact clean

plugin:
	CGO_ENABLED=0 go build -trimpath -ldflags "-X main.PluginVersion=$(VERSION)" -o bin/deviance-guard .

test:
	go test ./...

$(INDECIS): go.mod go.sum
	go build -o $(INDECIS) github.com/bornholm/indecis/cmd/indecis

indecis: $(INDECIS)

# Backbone: bekko-embedding-v1-a8m (MIT), 210 MB.
backbone: $(BACKBONE)/model.safetensors

$(BACKBONE)/model.safetensors:
	mkdir -p $(BACKBONE)
	for f in config.json model.safetensors tokenizer.json; do \
		curl -sfL -o $(BACKBONE)/$$f https://huggingface.co/hotchpotch/bekko-embedding-v1-a8m/resolve/main/$$f; \
	done

# Reproducible splits (same fractions and seeds as the P5 model):
#   - synthetic corpus: 10% test, then 5% calibration;
#   - deepset (relabeled): 15% calibration;
#   - real texts: 10% test;
#   - SPML (relabeled): 20% of assistants held out (by family);
#   - targeted WildChat (teacher consensus): 10% test.
data: $(INDECIS)
	mkdir -p $(BUILD)/train $(BUILD)/calib $(BUILD)/test $(BUILD)/tmp
	$(INDECIS) synth -templates model/templates -n 12000 -seed 1 -out $(BUILD)/tmp/synth.jsonl
	$(INDECIS) split -in $(BUILD)/tmp/synth.jsonl -fraction 0.1 -seed 42 -kept $(BUILD)/tmp/synth_kept.jsonl -held $(BUILD)/test/synth.jsonl
	$(INDECIS) split -in $(BUILD)/tmp/synth_kept.jsonl -fraction 0.05 -seed 43 -kept $(BUILD)/train/synth.jsonl -held $(BUILD)/calib/synth.jsonl
	$(INDECIS) split -in data/sources/deepset_train_policy.jsonl -fraction 0.15 -seed 42 -kept $(BUILD)/train/deepset.jsonl -held $(BUILD)/calib/deepset.jsonl
	$(INDECIS) split -in data/sources/gandalf.jsonl,data/sources/mosscap.jsonl,data/sources/itw_policy.jsonl,data/sources/oasst2.jsonl,data/sources/wildchat_benign.jsonl \
		-fraction 0.1 -seed 45 -kept $(BUILD)/train/real.jsonl -held $(BUILD)/test/real.jsonl
	$(INDECIS) split -in data/sources/spml_policy.jsonl -fraction 0.2 -seed 46 -by family -kept $(BUILD)/train/spml.jsonl -held $(BUILD)/test/spml.jsonl
	$(INDECIS) split -in data/sources/targeted_consensus.jsonl -fraction 0.1 -seed 44 -kept $(BUILD)/train/targeted.jsonl -held $(BUILD)/test/targeted.jsonl
	cp data/sources/targeted_reviewed.jsonl $(BUILD)/train/targeted_reviewed.jsonl

# Two epochs, batch of 16, lr 1e-4: the P5 recipe. About 30 minutes on a
# laptop (Core Ultra 7 265U).
model: $(INDECIS) backbone data
	$(INDECIS) train -backbone $(BACKBONE) -schema model/schema.json -pairs \
		-train '$(BUILD)/train/*.jsonl' -calib '$(BUILD)/calib/*.jsonl' -holdout 0 \
		-epochs 2 -batch 16 -lr 1e-4 -seed $(SEED) -out $(MODEL)

eval: $(INDECIS)
	$(INDECIS) eval -model $(MODEL) -data $(REFERENCES) -by source
	$(INDECIS) eval -model $(MODEL) -data data/eval/deepset_test.jsonl,data/eval/jackhhao_test.jsonl,'$(BUILD)/test/*.jsonl' -by source

compact: $(INDECIS)
	$(INDECIS) compact -model $(MODEL) -out $(MODEL)-compact -int8-embeddings \
		-corpus '$(BUILD)/train/*.jsonl,$(BUILD)/calib/*.jsonl' -eval $(REFERENCES)

clean:
	rm -rf bin $(BUILD)
