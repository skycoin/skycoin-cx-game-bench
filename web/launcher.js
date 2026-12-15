// launcher.js shows the games of games.json, grouped by day and prompt, and
// plays one in the player. window.gameBench holds the state of the player
// for the browser test: loading, running, exited or error.
"use strict";

(function () {
    const $ = (id) => document.getElementById(id);
    const bench = globalThis.gameBench = {state: "idle", exit: null, output: "", error: ""};
    let manifest = null;
    let current = null;
    let lastPlayed = null;

    function element(tag, className, text) {
        const e = document.createElement(tag);
        if (className) {
            e.className = className;
        }
        if (text !== undefined) {
            e.textContent = text;
        }
        return e;
    }

    function title(name) {
        return name.replace(/^\d+-/, "").split("-").map((w) => w[0].toUpperCase() + w.slice(1)).join(" ");
    }

    function megabytes(n) {
        return (n / 1048576).toFixed(1) + " MB";
    }

    function badge(label, check) {
        const status = check && check.status ? check.status : "not-run";
        const b = element("span", "badge badge-" + status, label + " " + status);
        if (check && check.detail) {
            b.title = check.detail;
        }
        return b;
    }

    function stats(result) {
        const parts = [];
        if (result.wall_seconds) {
            parts.push(Math.round(result.wall_seconds) + " s");
        }
        if (result.tokens_in || result.tokens_out) {
            parts.push((result.tokens_in + result.tokens_cache_read + result.tokens_cache_write).toLocaleString() + " in, " + result.tokens_out.toLocaleString() + " out");
        }
        if (result.cost_usd) {
            parts.push("$" + result.cost_usd.toFixed(3));
        }
        if (result.model === "reference") {
            parts.push("written by hand");
        }
        return parts.join(" · ");
    }

    function cartridge(pkg, game) {
        const card = element("article", "cartridge");
        const label = element("div", "cartridge-label");
        if (game.screenshot) {
            const img = element("img");
            img.src = game.screenshot;
            img.alt = title(game.name) + " by " + game.model;
            img.loading = "lazy";
            label.appendChild(img);
        } else {
            label.appendChild(element("div", "cartridge-blank", game.path ? "no screenshot" : "no game"));
        }
        card.appendChild(label);
        card.appendChild(element("h4", "cartridge-model", game.model));
        const badges = element("div", "badges");
        badges.appendChild(badge("build", game.result.build));
        badges.appendChild(badge("test", game.result.test));
        card.appendChild(badges);
        card.appendChild(element("p", "cartridge-stats", stats(game.result)));
        const play = element("button", "play", "Play");
        play.disabled = !game.path;
        play.addEventListener("click", () => gamePlay(pkg, game));
        card.appendChild(play);
        return card;
    }

    function galleryRender() {
        const gallery = $("gallery");
        gallery.textContent = "";
        for (const pkg of manifest.packages) {
            const day = element("section", "day");
            day.appendChild(element("h2", "day-title", pkg.day));
            day.appendChild(element("p", "day-meta", pkg.games.length + " games in one package of " + megabytes(pkg.size) + ", sha256 " + pkg.sha256.slice(0, 16)));
            const byPrompt = new Map();
            for (const game of pkg.games) {
                if (!byPrompt.has(game.name)) {
                    byPrompt.set(game.name, []);
                }
                byPrompt.get(game.name).push(game);
            }
            for (const [name, games] of byPrompt) {
                const row = element("div", "prompt-row");
                const head = element("div", "prompt-head");
                head.appendChild(element("h3", "prompt-title", title(name)));
                head.appendChild(element("p", "prompt-text", games[0].prompt));
                row.appendChild(head);
                const shelf = element("div", "shelf");
                for (const game of games) {
                    shelf.appendChild(cartridge(pkg, game));
                }
                row.appendChild(shelf);
                day.appendChild(row);
            }
            gallery.appendChild(day);
        }
    }

    function canvasFresh() {
        const old = $("screen");
        const canvas = old.cloneNode(false);
        old.replaceWith(canvas);
        return canvas;
    }

    async function gameStop() {
        if (!current) {
            return;
        }
        const child = current;
        child.stop();
        await child.exited.catch(() => {});
    }

    async function gamePlay(pkg, game) {
        await gameStop();
        lastPlayed = [pkg, game];
        const status = $("player-status");
        const output = $("player-output");
        $("player").hidden = false;
        $("player-title").textContent = title(game.name);
        $("player-model").textContent = game.model + " · " + pkg.day;
        $("player-prompt").textContent = game.prompt;
        $("player-code").href = game.url;
        $("player-result").href = game.url.replace(/game\.cx$/, "result.json");
        $("player-trace").hidden = !game.trace;
        $("player-trace").href = game.trace || "";
        $("player-stop").disabled = true;
        $("player-restart").disabled = true;
        output.textContent = "";
        Object.assign(bench, {state: "loading", exit: null, output: "", error: "", game: game.run + "/" + game.name});
        $("player").scrollIntoView({behavior: "smooth", block: "start"});
        try {
            status.textContent = "Loading cx.wasm...";
            const interpreter = await gameLoader.interpreterKey(manifest.interpreter, (got, size) => {
                status.textContent = "Loading cx.wasm, " + megabytes(got) + " of " + megabytes(size) + ". It is kept for the next visit.";
            });
            status.textContent = "Mounting the games of " + pkg.day + "...";
            await gameLoader.packageMount(pkg, (got, size) => {
                status.textContent = "Loading the games of " + pkg.day + ", " + megabytes(got) + " of " + megabytes(size);
            });
            const canvas = canvasFresh();
            const decoder = new TextDecoder();
            const sink = (b) => {
                const text = decoder.decode(b, {stream: true});
                output.textContent += text;
                bench.output += text;
                output.scrollTop = output.scrollHeight;
            };
            status.textContent = "Starting...";
            const child = gameLoader.gameStart(interpreter, game, canvas, {stdout: sink, stderr: sink});
            current = child;
            bench.state = "running";
            status.textContent = "Running. Click the screen for keys and the mouse.";
            $("player-stop").disabled = false;
            $("player-stop").onclick = () => gameStop();
            child.exited.then((code) => {
                if (current === child) {
                    current = null;
                }
                bench.state = "exited";
                bench.exit = code;
                status.textContent = "Ended with exit status " + code + ".";
                $("player-stop").disabled = true;
                $("player-restart").disabled = false;
            });
        } catch (e) {
            bench.state = "error";
            bench.error = String(e && e.message ? e.message : e);
            status.textContent = "Could not start the game: " + bench.error;
            $("player-restart").disabled = false;
        }
    }

    $("player-restart").addEventListener("click", () => {
        if (lastPlayed) {
            gamePlay(lastPlayed[0], lastPlayed[1]);
        }
    });

    // gameFind finds a game by <run>/<name>, as ?play= names it.
    function gameFind(id) {
        for (const pkg of manifest.packages) {
            for (const game of pkg.games) {
                if (game.run + "/" + game.name === id) {
                    return [pkg, game];
                }
            }
        }
        return null;
    }

    bench.play = (id) => {
        const found = gameFind(id);
        if (!found) {
            bench.state = "error";
            bench.error = "no game " + id;
            return false;
        }
        gamePlay(found[0], found[1]);
        return true;
    };
    bench.stop = gameStop;

    gameLoader.manifestRead().then((m) => {
        manifest = m;
        galleryRender();
        const id = new URLSearchParams(location.search).get("play");
        if (id) {
            bench.play(id);
        }
    }).catch((e) => {
        $("gallery-status").textContent = "Could not read games.json: " + e.message;
    });
})();
