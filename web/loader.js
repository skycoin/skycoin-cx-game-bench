// loader.js gets what a game needs and starts it, apart from the page that
// shows the games. The interpreter, cx.wasm, is kept in bottle's program
// store (the browser's Cache Storage) under its sha256, so a second visit
// does not download it again. The games of a bench day come as one tar.gz:
// its sha256 is checked, it is kept inflated in the store and mounted
// read-only at /games/<day> with proc.storeTreeMount, the tree mount of
// the desk's packages (bottle 75833fc, websh 7e4ce00).
"use strict";

(function () {
    const enable = "--enable=graphics,clock,random";
    const env = {PATH: "/bin", HOME: "/home/player", USER: "player"};

    async function hexSHA256(buffer) {
        const digest = await crypto.subtle.digest("SHA-256", buffer);
        return [...new Uint8Array(digest)].map((b) => b.toString(16).padStart(2, "0")).join("");
    }

    // download fetches url and reports the bytes so far to progress.
    async function download(url, size, progress) {
        const response = await fetch(url);
        if (!response.ok) {
            throw new Error("fetch " + url + ": HTTP " + response.status);
        }
        const reader = response.body.getReader();
        const parts = [];
        let received = 0;
        for (;;) {
            const {done, value} = await reader.read();
            if (done) {
                break;
            }
            parts.push(value);
            received += value.length;
            if (progress) {
                progress(received, size);
            }
        }
        return await new Blob(parts).arrayBuffer();
    }

    async function manifestRead() {
        const response = await fetch("games.json", {cache: "no-cache"});
        if (!response.ok) {
            throw new Error("games.json: HTTP " + response.status);
        }
        return response.json();
    }

    // interpreterKey makes sure cx.wasm is in the store and returns its key.
    async function interpreterKey(interpreter, progress) {
        const key = "cx-" + interpreter.sha256;
        if (await proc.storeHas(key)) {
            return key;
        }
        const bytes = await download(interpreter.url, interpreter.size, progress);
        const sum = await hexSHA256(bytes);
        if (sum !== interpreter.sha256) {
            throw new Error("cx.wasm has sha256 " + sum + ", the manifest says " + interpreter.sha256);
        }
        await proc.storePut(key, new Uint8Array(bytes));
        return key;
    }

    const mounted = new Map();

    // packageMount mounts the games of a day at pkg.mount, once a page.
    async function packageMount(pkg, progress) {
        if (mounted.has(pkg.mount)) {
            return mounted.get(pkg.mount);
        }
        const promise = (async () => {
            const key = "games-" + pkg.sha256;
            if (!(await proc.storeHas(key))) {
                const archive = await download(pkg.archive, pkg.size, progress);
                const sum = await hexSHA256(archive);
                if (sum !== pkg.sha256) {
                    throw new Error(pkg.archive + " has sha256 " + sum + ", the manifest says " + pkg.sha256);
                }
                const inflated = new Response(new Blob([archive]).stream().pipeThrough(new DecompressionStream("gzip")));
                const tar = await inflated.blob();
                if (tar.size !== pkg.tar_size) {
                    throw new Error(pkg.archive + " inflates to " + tar.size + " bytes, the manifest says " + pkg.tar_size);
                }
                await proc.storePut(key, tar);
            }
            jsfs.mkdirp("/games");
            proc.storeTreeMount(pkg.mount, key, pkg.entries);
            return key;
        })();
        mounted.set(pkg.mount, promise);
        promise.catch(() => mounted.delete(pkg.mount));
        return promise;
    }

    // gameStart runs a mounted game on the page thread, where the canvas
    // is: cx gives the page its event loop at each glfw.SwapBuffers. It
    // returns the process with stop(), which asks the window to close and
    // kills the process if it has not ended 2 seconds later.
    function gameStart(interpreter, game, canvas, sinks) {
        globalThis.cxfxCanvas = canvas;
        const folder = game.path.slice(0, game.path.lastIndexOf("/"));
        jsfs.mkdirp(env.HOME);
        const child = proc.spawn({
            argv: ["cx", enable, game.path], store: interpreter, cwd: folder, env,
            stdout: sinks.stdout, stderr: sinks.stderr,
        });
        child.stop = () => {
            canvas.dispatchEvent(new Event("cxfxclose"));
            setTimeout(() => child.kill(true), 2000);
        };
        return child;
    }

    globalThis.gameLoader = {manifestRead, interpreterKey, packageMount, gameStart};
})();
