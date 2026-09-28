package main

import (
	"context"
	"log/slog"
	"os"
	"runtime/debug"
	"strconv"

	"github.com/xolo-gateway/xolo/pkg/pluginsdk"

	"github.com/bornholm/indecis"
)

// Le modèle est désigné par INJECTION_GUARD_MODEL_DIR (répertoire écrit par
// indecis.Model.Save) et la question par INJECTION_GUARD_QUESTION (« injection » par
// défaut). Sans modèle, le plugin reste utilisable et le dit sur
// model_ready.
func main() {
	p := &Plugin{}
	if dir := env("MODEL_DIR"); dir != "" {
		question := env("QUESTION")
		if question == "" {
			question = "injection"
		}
		b, err := loadBackend(dir, question)
		if err != nil {
			slog.Error("injection-guard : modèle non chargé", slog.String("dir", dir), slog.Any("error", err))
		} else {
			p.Backend = b
			slog.Info("injection-guard : modèle chargé", slog.String("dir", dir), slog.String("version", b.Info().Version))
		}
	}
	pluginsdk.Serve(p)
}

func loadBackend(dir, question string) (*modelBackend, error) {
	// Tous les cœurs : un texte de moins de 1024 tokens n'en utilise de
	// toute façon qu'un, les longs se répartissent.
	threads := 0
	if v, err := strconv.Atoi(env("THREADS")); err == nil && v >= 0 {
		threads = v
	}
	opts := []indecis.Option{indecis.WithThreads(threads)}
	// Couches en int8 quand le processeur a AVX-VNNI : deux fois plus
	// rapide, décisions inchangées sur la référence. INJECTION_GUARD_INT8=0 revient
	// au float32.
	if env("INT8") != "0" {
		opts = append(opts, indecis.WithInt8())
	}
	m, err := indecis.Load(dir, opts...)
	if err != nil {
		return nil, err
	}
	// Une requête à vide prépare les poids pour l'inférence (la première
	// requête réelle n'en paie pas le coût), puis la mémoire temporaire du
	// chargement est rendue au système.
	if _, err := m.Decide(context.Background(), "warm-up"); err != nil {
		return nil, err
	}
	debug.FreeOSMemory()
	return newModelBackend(m, question)
}

// env lit INJECTION_GUARD_<name>, ou à défaut l'ancien nom INDECIS_<name>.
func env(name string) string {
	if v, ok := os.LookupEnv("INJECTION_GUARD_" + name); ok {
		return v
	}
	return os.Getenv("INDECIS_" + name)
}
