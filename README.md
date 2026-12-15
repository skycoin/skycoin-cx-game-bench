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
- The loader, `web/loader.js`, installs packages and starts their programs
  with [bottle](https://github.com/0magnet/bottle). It knows nothing about
  the bench.
- The launcher, `web/index.html` and `web/launcher.js`, shows the games.
- The games are cartridges: packages in the format below. The games of one
  bench day are one package, `gamebench-<day>`.

The bench data of each game, its model, prompt, build and test status,
tokens and cost, is in its `result.json`. The gallery collects it in
`bench.json`, which only the launcher reads.

## Package format

A CX game is installed as a package of the desk's package format, the one
websh installs (`packageManifest` in websh `shell/package.go`). The same
format serves the bench, a games repository and any page that installs
games.

The package index, `games.json`, names the interpreter and lists package
manifests:

```json
{
 "interpreter": {
  "url": "cx.wasm",
  "sha256": "<sha256 of cx.wasm>",
  "size": 30688396,
  "args": ["--enable=graphics,clock,random"]
 },
 "packages": [
  {
   "name": "gamebench-2026-12-15",
   "version": "2026-12-15",
   "archive": "packages/gamebench-2026-12-15.tar.gz",
   "sha256": "<sha256 of the archive>",
   "size": 16256,
   "programs": {
    "reference-0005-neon-snake": "usr/lib/gamebench-2026-12-15/reference/0005-neon-snake/game.cx"
   },
   "files": ["usr/lib/gamebench-2026-12-15/reference/0005-neon-snake/game.cx"]
  }
 ]
}
```

- `interpreter` is skycoin-cx built for js/wasm with the `cxfx` tag. A
  program runs as `cx <args...> <program path>`, with its folder as the
  working folder. URLs are relative to the index.
- Each entry of `packages` is a desk package manifest. `name` has no
  slash or space. `archive` is a `tar.gz` and `sha256` and `size` are those
  of the archive. `programs` maps a command name to the path of its `.cx`
  file in the archive. `files` lists every file in the archive.
- The archive holds its tree under `usr/lib/<name>/`, as a Linux package
  does. Folders above the tree are allowed and skipped. A file of a game,
  such as an image, goes in the tree beside its `.cx`.

To install a package, the loader downloads the archive, checks its sha256,
keeps the inflated tar in bottle's store, reads the tar headers for the
offset and size of each member under `usr/lib/<name>/` (as websh does), and
mounts the tree read-only at `/usr/lib/<name>` with `proc.storeTreeMount`.
A program then runs from `/<path in the archive>`.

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
build/gamebench run -model claude-haiku-5-5 -api-key-file ~/.config/anthropic-bench.key -max-reply-tokens 64000 -max-cost-usd 2
```

Any model on OpenRouter works the same way:

```
build/gamebench run -model qwen/qwen3.8-27b -provider openrouter -upstream https://openrouter.ai/api/v1/chat/completions -api-key-file ~/.config/openrouter-bench.key -max-reply-tokens 64000 -max-cost-usd 3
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
