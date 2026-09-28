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

// The model is designated by INJECTION_GUARD_MODEL_DIR (directory written
// by indecis.Model.Save) and the question by INJECTION_GUARD_QUESTION
// ("injection" by default). Without a model, the plugin stays usable and
// says so on model_ready.
func main() {
	p := &Plugin{}
	if dir := env("MODEL_DIR"); dir != "" {
		question := env("QUESTION")
		if question == "" {
			question = "injection"
		}
		b, err := loadBackend(dir, question)
		if err != nil {
			slog.Error("injection-guard: model not loaded", slog.String("dir", dir), slog.Any("error", err))
		} else {
			p.Backend = b
			slog.Info("injection-guard: model loaded", slog.String("dir", dir), slog.String("version", b.Info().Version))
		}
	}
	pluginsdk.Serve(p)
}

func loadBackend(dir, question string) (*modelBackend, error) {
	// All cores: a text under 1024 tokens only uses one anyway, long ones
	// spread out.
	threads := 0
	if v, err := strconv.Atoi(env("THREADS")); err == nil && v >= 0 {
		threads = v
	}
	opts := []indecis.Option{indecis.WithThreads(threads)}
	// Layers in int8 when the processor has AVX-VNNI: twice as fast,
	// decisions unchanged on the reference. INJECTION_GUARD_INT8=0 falls
	// back to float32.
	if env("INT8") != "0" {
		opts = append(opts, indecis.WithInt8())
	}
	m, err := indecis.Load(dir, opts...)
	if err != nil {
		return nil, err
	}
	// An empty request prepares the weights for inference (the first real
	// request does not pay its cost), then the temporary memory used for
	// loading is returned to the system.
	if _, err := m.Decide(context.Background(), "warm-up"); err != nil {
		return nil, err
	}
	debug.FreeOSMemory()
	return newModelBackend(m, question)
}

// env reads INJECTION_GUARD_<name>, or failing that the old name
// INDECIS_<name>.
func env(name string) string {
	if v, ok := os.LookupEnv("INJECTION_GUARD_" + name); ok {
		return v
	}
	return os.Getenv("INDECIS_" + name)
}
