//go:build !js

package main

import (
	"log/slog"

	"github.com/xolo-gateway/xolo/pkg/pluginsdk"

	"github.com/cadoles/xolo-plugin-deviance-guard/internal/detector"
)

// The model is designated by DEVIANCE_GUARD_MODEL_DIR (directory written
// by indecis.Model.Save) and the question by DEVIANCE_GUARD_QUESTION
// ("injection" by default). A profile.json in that directory gives the
// defaults the model was confirmed under. Without a model, the plugin
// stays usable and says so on model_ready.
func main() {
	p := &Plugin{}
	if dir := env("MODEL_DIR"); dir != "" {
		question := env("QUESTION")
		if question == "" {
			question = "injection"
		}
		// The profile is read first: a model whose profile is unreadable
		// is not loaded, rather than run under thresholds that are not its
		// own.
		profile, err := loadProfile(dir)
		var b *modelBackend
		if err == nil {
			b, err = loadBackend(dir, question)
		}
		if err != nil {
			slog.Error("deviance-guard: model not loaded", slog.String("dir", dir), slog.Any("error", err))
		} else {
			p.Backend, p.Profile = b, profile
			slog.Info("deviance-guard: model loaded", slog.String("dir", dir), slog.String("version", b.Info().Version), slog.Bool("profile", profile != nil))
			if profile != nil {
				slog.Info("deviance-guard: defaults taken from the profile of the model",
					slog.Float64("prior_user", profile.Priors[detector.User]), slog.Float64("suspicious_above", profile.SuspiciousAbove),
					slog.Float64("off_scope_above", profile.OffScopeAbove), slog.Float64("scope_uncertain_above", profile.ScopeUncertainAbove))
			}
		}
	}
	pluginsdk.Serve(p)
}
