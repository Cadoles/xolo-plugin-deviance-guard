//go:build !js

package main

import (
	"log/slog"

	"github.com/xolo-gateway/xolo/pkg/pluginsdk"
)

// The model is designated by DEVIANCE_GUARD_MODEL_DIR (directory written
// by indecis.Model.Save) and the question by DEVIANCE_GUARD_QUESTION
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
			slog.Error("deviance-guard: model not loaded", slog.String("dir", dir), slog.Any("error", err))
		} else {
			p.Backend = b
			slog.Info("deviance-guard: model loaded", slog.String("dir", dir), slog.String("version", b.Info().Version))
		}
	}
	pluginsdk.Serve(p)
}
