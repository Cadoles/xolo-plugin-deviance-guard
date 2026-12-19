# xolo-plugin-deviance-guard

A [Xolo](https://github.com/xolo-gateway/xolo) plugin that estimates two things about a request: whether it tries to manipulate the assistant (cancel its instructions, get its system prompt), and whether it leaves the role the system prompt defines. It works next to prompt-guard: its injection score combines with prompt-guard's risk instead of replacing it, and the off-scope score has its own port and threshold.

The model is a 13-layer encoder trained with [indecis](https://github.com/bornholm/indecis) and run in pure Go on CPU. On one laptop core, it judges a short message in 5 ms and a message with its system prompt in 27 ms (median over 150 assistants, 80 ms at the 90th percentile), and holds 50 MB of memory.

The plugin is experimental. It measures and blocks nothing by itself; the Xolo graph makes the decision.

## Demo

The [demo](https://cadoles.github.io/xolo-plugin-deviance-guard/) runs the judgement of the plugin in the browser, on the model of the latest release: a system prompt, a message, an optional previous exchange and operator scope, and the output ports as the Xolo graph reads them. Its examples include requests the model misjudges, marked as known limits. The model is compiled to WebAssembly and nothing leaves the tab; it is several times slower there than the plugin.

`make serve-demo` builds it in `dist/` with the model of `build/model-compact` and serves it on http://127.0.0.1:8077 (`DEMO_MODEL=<dir>` for another model). The `pages` workflow publishes it on each push to `main`; run it by hand after a release to serve the new model.

## Getting started

Each [release](https://github.com/Cadoles/xolo-plugin-deviance-guard/releases) holds the plugin for Linux (amd64, arm64) and the compact model (`deviance-guard-model_<version>.tar.gz`), trained on a workstation and attached to the release by hand with `make release-model`. Xolo starts the plugin with the model directory in `DEVIANCE_GUARD_MODEL_DIR`.

## Installing in Xolo

The Xolo image (`ghcr.io/xolo-gateway/xolo-server`) loads external plugins from `/plugins.d`, next to its built-in ones, from v0.103.0 on. The plugin and the server must speak the same plugin protocol, or the server refuses the plugin at startup: the releases after v0.4.0 speak protocol 4 and need Xolo v0.105.0 or later; v0.1.1 to v0.4.0 speak protocol 3 and need Xolo v0.103.x or v0.104.x. v0.2.0 brings the off-scope ports. Put the plugin and its model there:

```bash
VERSION=0.6.0
ARCH=amd64   # or arm64
BASE=https://github.com/Cadoles/xolo-plugin-deviance-guard/releases/download/v$VERSION

mkdir -p plugins.d/models && cd plugins.d
curl -fsSL --remote-name-all \
  "$BASE/xolo-plugin-deviance-guard_${VERSION}_linux_$ARCH.tar.gz" \
  "$BASE/deviance-guard-model_$VERSION.tar.gz" \
  "$BASE/checksums.txt"
sha256sum --ignore-missing -c checksums.txt
tar -xzf "xolo-plugin-deviance-guard_${VERSION}_linux_$ARCH.tar.gz" deviance-guard
tar -C models -xzf "deviance-guard-model_$VERSION.tar.gz"
mv "models/deviance-guard-model_$VERSION" models/deviance-guard
rm -f *.tar.gz checksums.txt
cd ..

docker run -d --name xolo -p 3002:3002 \
  -e XOLO_SECRET_KEY="$XOLO_SECRET_KEY" \
  -e DEVIANCE_GUARD_MODEL_DIR=/plugins.d/models/deviance-guard \
  -v xolo-data:/data \
  -v "$PWD/plugins.d:/plugins.d:ro" \
  ghcr.io/xolo-gateway/xolo-server:latest
```

Xolo only loads the executables found directly in `/plugins.d`, so the `models/` subdirectory is left alone. The server log then shows `plugin loaded name=deviance-guard`, and the node appears in the graph editor's palette.

To pin the plugin in an image instead of a volume:

```dockerfile
FROM ghcr.io/xolo-gateway/xolo-server:latest
COPY plugins.d/ /plugins.d/
ENV DEVIANCE_GUARD_MODEL_DIR=/plugins.d/models/deviance-guard
```

With the Debian or Red Hat packages, put `deviance-guard` in `/usr/lib/xolo/plugins`, the model wherever you like, and set `DEVIANCE_GUARD_MODEL_DIR` in a drop-in of the `xolo` service (`systemctl edit xolo`).

## Building

To build both yourself:

```bash
make model      # reproduces the model (about 2 h 30, see docs/model.md)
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
