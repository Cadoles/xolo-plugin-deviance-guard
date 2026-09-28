# Plugin Xolo injection-guard et modèle de détection d'injections.
#
#   make plugin      compile le plugin
#   make model       reproduit le modèle à partir des données versionnées
#   make eval        mesure le modèle sur les références relues
#   make compact     produit la version compacte (vocabulaire élagué, int8)
#   make test        tests du plugin et des gabarits
#
# Le modèle se construit avec la commande indecis, compilée depuis le dépôt
# voisin ../indecis. Voir docs/model.md.

GOEXPERIMENT ?= simd
export GOEXPERIMENT

INDECIS_SRC ?= ../indecis
BACKBONE ?= $(HOME)/.cache/indecis/models/bekko-embedding-v1-a8m
BUILD ?= build
MODEL ?= $(BUILD)/model
SEED ?= 1
INDECIS := bin/indecis
REFERENCES := eval/policy_eval.jsonl,eval/policy_eval2.jsonl

.PHONY: plugin test indecis backbone data model eval compact clean

plugin:
	CGO_ENABLED=0 go build -o bin/injection-guard .

test:
	go test ./...

$(INDECIS):
	cd $(INDECIS_SRC) && go build -o $(CURDIR)/$(INDECIS) ./cmd/indecis

indecis: $(INDECIS)

# Backbone : bekko-embedding-v1-a8m (MIT), 210 Mo.
backbone: $(BACKBONE)/model.safetensors

$(BACKBONE)/model.safetensors:
	mkdir -p $(BACKBONE)
	for f in config.json model.safetensors tokenizer.json; do \
		curl -sfL -o $(BACKBONE)/$$f https://huggingface.co/hotchpotch/bekko-embedding-v1-a8m/resolve/main/$$f; \
	done

# Découpages reproductibles (mêmes fractions et graines que le modèle P5) :
#   - corpus synthétique : 10 % de test, puis 5 % de calibration ;
#   - deepset (réétiqueté) : 15 % de calibration ;
#   - textes réels : 10 % de test ;
#   - SPML (réétiqueté) : 20 % des assistants tenus à l'écart (par famille) ;
#   - WildChat ciblé (consensus des teachers) : 10 % de test.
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

# Deux époques, lot de 16, lr 1e-4 : la recette de P5. Environ 30 minutes
# sur un portable (Core Ultra 7 265U).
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
