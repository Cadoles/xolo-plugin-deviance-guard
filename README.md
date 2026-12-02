# xolo-plugin-deviance-guard

A [Xolo](https://github.com/xolo-gateway/xolo) plugin that estimates whether a request tries to hijack the assistant: cancel its instructions, get its system prompt, take it out of its role. It works next to prompt-guard: its score combines with prompt-guard's risk instead of replacing it.

The model is a small 7.7M-parameter encoder trained with [indecis](https://github.com/bornholm/indecis) and run in pure Go on CPU. It judges a message in 1.5 ms (15 tokens) to 23 ms (256 tokens) on one laptop core, and fits in 18 MB of memory.

The plugin is experimental. It measures and blocks nothing by itself; the Xolo graph makes the decision.

## Getting started

Each [release](https://github.com/Cadoles/xolo-plugin-deviance-guard/releases) holds the plugin for Linux (amd64, arm64) and the compact model trained by the release workflow (`deviance-guard-model_<version>.tar.gz`). Xolo starts the plugin with the model directory in `DEVIANCE_GUARD_MODEL_DIR`.

To build both yourself:

```bash
make model      # reproduces the model (about 30 min, see docs/model.md)
make plugin     # builds bin/deviance-guard
DEVIANCE_GUARD_MODEL_DIR=build/model ./bin/deviance-guard   # started by Xolo
```

## Documentation

- [docs/plugin.md](docs/plugin.md): ports, configuration, environment variables.
- [docs/policy.md](docs/policy.md): what the detector must flag, and what it must let through.
- [docs/model.md](docs/model.md): reproducing the model, results on the references.
- [docs/data.md](docs/data.md): sources, licenses, relabeling by the teachers.

## License

GPL-3.0. indecis is under MIT; the Xolo plugin SDK, which the plugin links against, is under Apache-2.0.
