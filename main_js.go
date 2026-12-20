//go:build js

// The browser build of the demo: the judgement of the plugin, without
// Xolo, in a Web Worker (demo/wasm/worker.js). The worker puts the model
// files in an in-memory file system (demo/wasm/memfs.js) under /model,
// then runs this program, which loads the model, frees those files and
// exposes judge to the worker. Nothing leaves the browser tab.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"runtime/debug"
	"syscall/js"
	"time"

	"github.com/bornholm/indecis"

	"github.com/cadoles/xolo-plugin-deviance-guard/internal/detector"
)

const modelDir = "/model"

func main() {
	self := js.Global()
	start := time.Now()
	profile, err := loadProfile(modelDir)
	if err != nil {
		self.Call("onGoError", "profil du modèle : "+err.Error())
		return
	}
	b, err := loadBackend(modelDir, "injection")
	if err != nil {
		self.Call("onGoError", "chargement du modèle : "+err.Error())
		return
	}
	base := defaultConfig()
	if profile != nil {
		base = *profile
	}
	// The model is now in Go's memory: the copies in the file system
	// would only double the tab's memory.
	os.RemoveAll(modelDir)
	debug.FreeOSMemory()

	// judge(configJSON, messagesJSON) answers with the output ports of
	// the node, as Xolo would read them, and the time the model took.
	self.Set("judge", js.FuncOf(func(_ js.Value, args []js.Value) any {
		// A worker.js of another build passes other arguments: an index
		// out of range would stop the Go program for good.
		if len(args) != 2 {
			return promise(func() (any, error) {
				return nil, fmt.Errorf("la page et le module ne sont pas de la même version : rechargez la page")
			})
		}
		config, messagesJSON := args[0].String(), args[1].String()
		return promise(func() (any, error) {
			cfg := parseConfigOver(base, config)
			t := time.Now()
			a, ready := assess(context.Background(), b, cfg, messagesJSON, nil)
			out := outputs(cfg, a, ready)
			out["seconds"] = time.Since(t).Seconds()
			body, err := json.Marshal(out)
			if err != nil {
				return nil, err
			}
			return string(body), nil
		})
	}))
	h := indecis.DetectHardware()
	self.Call("onGoReady", map[string]any{
		"seconds": time.Since(start).Seconds(),
		"version": b.Info().Version,
		"scope":   b.Info().Scope,
		"profile": map[string]any{
			"prior_user":            base.Priors[detector.User],
			"suspicious_above":      base.SuspiciousAbove,
			"off_scope_above":       base.OffScopeAbove,
			"scope_uncertain_above": base.ScopeUncertainAbove,
		},
		"simd":         h.SIMD,
		"simdEmulated": h.SIMDEmulated,
		"vectorBits":   h.VectorBits,
	})
	select {}
}

// promise runs f outside the JavaScript callback, which must not block,
// and settles a Promise with its result.
func promise(f func() (any, error)) js.Value {
	return js.Global().Get("Promise").New(js.FuncOf(func(_ js.Value, args []js.Value) any {
		resolve, reject := args[0], args[1]
		go func() {
			v, err := f()
			if err != nil {
				reject.Invoke(js.Global().Get("Error").New(err.Error()))
				return
			}
			resolve.Invoke(v)
		}()
		return nil
	}))
}
