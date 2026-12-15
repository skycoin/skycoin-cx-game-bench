# skycoin-cx-game-bench

Language models write small games in [CX](https://github.com/skycoin/skycoin-cx)
from short prompts. A coding agent written in CX, cx-agent of
[skycoin-cx-agents](https://github.com/skycoin/skycoin-cx-agents), drives each
model. Every game is compiled, played in a headless browser, and published in
a gallery where people play it too.

Gallery: https://skycoin.github.io/skycoin-cx-game-bench/

## Layout

```
prompts/NNNN-name.txt          the prompts, one game each
bench/game-guide.txt           the CX and graphics guide that goes before every prompt
runs/<date>-<model>/NNNN-name/ one game of one model
    game.cx                    the game the model wrote
    trace.tape.gz              the cx-agent tape: every model request, reply and tool call
    screenshot.png             the canvas after the browser test played it
    result.json                build and test status, time, rounds, tokens and cost
cmd/gamebench/                 runs the bench, builds and tests games, writes the gallery
cmd/cx/                        the cx of the page, built for js/wasm with WebGL2
web/                           the gallery page
```

`runs/<date>-reference/` holds one game per prompt written by hand. Its
result.json says `"model": "reference"`. These games show that every prompt
can be done in CX in the browser. They are not model output.

## How a run works

`gamebench run` gives cx-agent one message per prompt: the guide, then the
prompt. cx-agent sends its requests to `backendstore serve` of
skycoin-cx-agents, which alone holds the API key and forwards them to the
model. cx-agent writes `/spiffs/game.cx` with its file tools and may call the
`check` tool, which compiles the game with the same cx.wasm the page runs,
under Node. When the agent ends its turn, the game, the compressed tape and
result.json go to `runs/<date>-<model>/`.

`gamebench test` serves the gallery, opens each game of a run in headless Brave
with WebGL on the GPU, clicks the canvas and presses the arrow keys, space and
enter, then saves a screenshot. A game passes when it still runs or ended with
status 0, drew at least two colors and printed no error.

## The gallery

The page keeps four parts apart.

- The interpreter is `cx.wasm`, skycoin-cx built for js/wasm with the `cxfx`
  tag, so `sys/gl` and `sys/glfw` draw with WebGL2. The loader keeps it in the
  browser's Cache Storage under its sha256, so it downloads once.
- The loader, `web/loader.js`, checks and mounts packages and starts games
  with [bottle](https://github.com/0magnet/bottle).
- The launcher, `web/index.html` and `web/launcher.js`, shows the games.
- The games are cartridges. The games of one bench day are one `tar.gz`
  package. The loader checks its sha256, keeps the inflated tar in the
  store and mounts it read-only at `/games/<day>` with bottle's
  `proc.storeTreeMount`, the tree mount the desk uses for its packages.

`games.json` is the manifest. It names the interpreter with its url, size and
sha256, and each day package with its archive, size, sha256 and the tree
entries the mount needs. Each game in it has its name, model, size, sha256
and url.

## Run the bench for one model

Needs Go and Node. The test step needs Brave or Chrome.

```
git clone https://github.com/skycoin/skycoin-cx-game-bench
cd skycoin-cx-game-bench
make tools
```

`make tools` builds `build/cx` (runs cx-agent), `build/backendstore` (holds
the key and talks to the model), `build/cx.wasm` (the cx of the page, used by
the check tool and the gallery) and `build/gamebench`.

Run every prompt with an Anthropic model. The key file holds only the key.
`-max-cost-usd` stops the run before the next prompt once it costs more.

```
build/gamebench run -model claude-haiku-5-5 -api-key-file ~/.config/anthropic-bench.key -max-reply-tokens 32000 -max-cost-usd 2
```

Any model on OpenRouter works the same way:

```
build/gamebench run -model qwen/qwen3.8-27b -provider openrouter -upstream https://openrouter.ai/api/v1/chat/completions -api-key-file ~/.config/openrouter-bench.key -max-reply-tokens 32000 -max-cost-usd 3
```

`-games 0005-neon-snake` runs only the named prompts. The games go to
`runs/<date>-<model>/`, with the date in UTC.

Then play every game of the run in headless Brave. This writes the screenshots
and the test status into the run folder.

```
build/gamebench site -out _site
build/gamebench test -run runs/2026-12-15-claude-haiku-5-5 -site _site -browser /usr/bin/brave
```

`build/gamebench build -run runs/<run>` compiles the games of a run again,
which is how a folder of games written by hand gets its result.json.

## Upload a run

A run is uploaded as a pull request that adds its folder under `runs/`.
From a fork of this repository:

```
git checkout -b run-2026-12-15-claude-haiku-5-5
git add runs/2026-12-15-claude-haiku-5-5
git commit -m "runs: add claude-haiku-5-5 of 2026-12-15"
git push origin run-2026-12-15-claude-haiku-5-5
gh pr create --repo skycoin/skycoin-cx-game-bench --base main --fill
```

The gallery is rebuilt from `runs/` when the pull request is merged.

## Play the games locally

```
make tools
build/gamebench site -out _site
build/gamebench serve -site _site -listen 127.0.0.1:8080
```

Then open http://127.0.0.1:8080/.

## Checks

`make check` runs `go vet` and `go test`. After `make tools` the tests also
compile the example program of the guide with cx.wasm.
