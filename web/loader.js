// loader.js installs packages of the desk's package format and starts their
// programs, apart from the page that shows them. The interpreter, cx.wasm,
// is kept in bottle's program store (the browser's Cache Storage) under its
// sha256, so a second visit does not download it again. A package's tar.gz
// is checked against its sha256, kept inflated in the store and mounted
// read-only at /usr/lib/<name> with proc.storeTreeMount, as the desk
// installs packages (websh shell/package.go, bottle 75833fc). Nothing here
// knows about the bench. The format is under "Package format" in README.md.
"use strict";

(function () {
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

    // indexRead reads a package index, games.json by default. Archive and
    // interpreter URLs in it are taken relative to the index.
    async function indexRead(url) {
        const address = new URL(url || "games.json", location.href);
        const response = await fetch(address, {cache: "no-cache"});
        if (!response.ok) {
            throw new Error(address + ": HTTP " + response.status);
        }
        const index = await response.json();
        index.interpreter.url = new URL(index.interpreter.url, address).href;
        for (const pkg of index.packages) {
            pkg.archive = new URL(pkg.archive, address).href;
        }
        return index;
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
            throw new Error("cx.wasm has sha256 " + sum + ", the index says " + interpreter.sha256);
        }
        await proc.storePut(key, new Uint8Array(bytes));
        return key;
    }

    function tarString(bytes, start, length) {
        let end = start;
        while (end < start + length && bytes[end] !== 0) {
            end++;
        }
        return new TextDecoder().decode(bytes.subarray(start, end));
    }

    function tarNumber(bytes, start, length) {
        const text = tarString(bytes, start, length).trim();
        return text ? parseInt(text, 8) : 0;
    }

    function pathClean(p) {
        const parts = [];
        for (const part of p.split("/")) {
            if (part === "..") {
                return "";
            }
            if (part && part !== ".") {
                parts.push(part);
            }
        }
        return parts.join("/");
    }

    // packageTree walks a ustar or pax tar and returns the members under
    // usr/lib/<name> as storeTreeMount takes them, the way websh's
    // packageTarRead does: path in the tree, type, mode, size and offset.
    function packageTree(tar, name) {
        const root = "usr/lib/" + name;
        const entries = [];
        let pax = {};
        for (let at = 0; at + 512 <= tar.length;) {
            const header = tar.subarray(at, at + 512);
            if (header.every((b) => b === 0)) {
                break;
            }
            let path = tarString(header, 0, 100);
            const prefix = tarString(header, 345, 155);
            if (prefix) {
                path = prefix + "/" + path;
            }
            const type = String.fromCharCode(header[156] || 48);
            let size = tarNumber(header, 124, 12);
            const mode = tarNumber(header, 100, 8) & 0o777;
            const mtime = tarNumber(header, 136, 12);
            const data = at + 512;
            if (pax.size !== undefined) {
                size = Number(pax.size);
            }
            if (pax.path !== undefined) {
                path = pax.path;
            }
            at = data + Math.ceil(size / 512) * 512;
            if (type === "x" || type === "g") {
                const records = new TextDecoder().decode(tar.subarray(data, data + size));
                const next = {};
                for (const line of records.split("\n")) {
                    const m = line.match(/^\d+ ([^=]+)=(.*)$/);
                    if (m) {
                        next[m[1]] = m[2];
                    }
                }
                if (type === "x") {
                    pax = next;
                }
                continue;
            }
            pax = {};
            const p = pathClean(path);
            if (p !== root && !p.startsWith(root + "/")) {
                continue;
            }
            const entry = {p: p.slice(root.length + 1), m: mode, mt: mtime * 1000};
            if (type === "5") {
                entry.t = "d";
            } else if (type === "2") {
                entry.t = "l";
                entry.l = tarString(header, 157, 100);
            } else if (type === "0") {
                Object.assign(entry, {t: "f", s: size, o: data});
            } else {
                continue;
            }
            entries.push(entry);
        }
        return entries;
    }

    const mounted = new Map();

    // packageInstall mounts a package at /usr/lib/<name>, once a page, and
    // returns where it is mounted.
    async function packageInstall(pkg, progress) {
        if (mounted.has(pkg.name)) {
            return mounted.get(pkg.name);
        }
        const promise = (async () => {
            const key = "pkg-" + pkg.sha256;
            let tar;
            if (await proc.storeHas(key)) {
                tar = new Uint8Array(await (await proc.storeGet(key)).arrayBuffer());
            } else {
                const archive = await download(pkg.archive, pkg.size, progress);
                const sum = await hexSHA256(archive);
                if (sum !== pkg.sha256) {
                    throw new Error(pkg.archive + " has sha256 " + sum + ", the index says " + pkg.sha256);
                }
                const inflated = new Response(new Blob([archive]).stream().pipeThrough(new DecompressionStream("gzip")));
                tar = new Uint8Array(await inflated.arrayBuffer());
                await proc.storePut(key, tar);
            }
            const mount = "/usr/lib/" + pkg.name;
            jsfs.mkdirp("/usr/lib");
            proc.storeTreeMount(mount, key, packageTree(tar, pkg.name));
            return mount;
        })();
        mounted.set(pkg.name, promise);
        promise.catch(() => mounted.delete(pkg.name));
        return promise;
    }

    // programStart runs a program of an installed package on the page
    // thread, where the canvas is: cx gives the page its event loop at each
    // glfw.SwapBuffers. It returns the process with stop(), which asks the
    // window to close and kills the process if it has not ended 2 seconds
    // later.
    function programStart(interpreter, key, pkg, program, canvas, sinks) {
        globalThis.cxfxCanvas = canvas;
        const file = "/" + pathClean(pkg.programs[program]);
        jsfs.mkdirp(env.HOME);
        const child = proc.spawn({
            argv: ["cx", ...(interpreter.args || []), file], store: key,
            cwd: file.slice(0, file.lastIndexOf("/")), env,
            stdout: sinks.stdout, stderr: sinks.stderr,
        });
        child.stop = () => {
            canvas.dispatchEvent(new Event("cxfxclose"));
            setTimeout(() => child.kill(true), 2000);
        };
        return child;
    }

    globalThis.gameLoader = {indexRead, interpreterKey, packageTree, packageInstall, programStart};
})();
