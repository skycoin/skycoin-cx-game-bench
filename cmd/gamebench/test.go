package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

// testRun plays every game of a run folder in headless Brave on the site
// that gamebench site wrote: it starts the game from the gallery, clicks
// the screen and presses keys, then saves a screenshot of the canvas. A
// game passes when it is still running or ended with status 0, drew at
// least two colors and printed no error.
func testRun(args []string) error {
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	run := flags.String("run", "", "the run folder, runs/<date>-<model>")
	site := flags.String("site", "_site", "the site gamebench site wrote, which must hold the run")
	browser := flags.String("browser", "brave", "Brave or Chrome binary, run headless")
	only := flags.String("games", "", "comma separated game folders to test, default all")
	galleryURL := flags.String("url", "", "test a gallery served here, such as the published one, instead of -site")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *run == "" {
		return errors.New("-run is required")
	}
	runName := filepath.Base(filepath.Clean(*run))
	dirs, err := gameFolders(*run)
	if err != nil {
		return err
	}
	base := strings.TrimSuffix(*galleryURL, "/")
	if base == "" {
		served, stopServer, err := siteServe(*site)
		if err != nil {
			return err
		}
		defer stopServer()
		base = served
	}
	b, err := browserStart(*browser)
	if err != nil {
		return err
	}
	defer b.browserStop()
	fmt.Println("browser", b.version)
	passed, tested := 0, 0
	for _, dir := range dirs {
		name := filepath.Base(dir)
		if *only != "" && !strings.Contains(","+*only+",", ","+name+",") {
			continue
		}
		tested++
		r, err := resultRead(dir)
		if err != nil {
			return fmt.Errorf("%s: run gamebench build first: %w", dir, err)
		}
		if !fileExists(filepath.Join(dir, gameFileName)) {
			r.Test = CheckStatus{Status: statusNotRun, Detail: "no game.cx"}
		} else {
			png, status := gamePlayTest(b, base, runName+"/"+name)
			r.Test = status
			if png != nil {
				if err := os.WriteFile(filepath.Join(dir, screenshotFileName), png, 0o644); err != nil {
					return err
				}
				r.Files.Screenshot = screenshotFileName
			}
		}
		if r.Test.Status == statusPass {
			passed++
		}
		fmt.Printf("%s %s: test %s %s\n", runName, name, r.Test.Status, firstLine(r.Test.Detail))
		if err := resultWrite(dir, r); err != nil {
			return err
		}
	}
	fmt.Printf("%d of %d games pass\n", passed, tested)
	return nil
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// gameErrorText is output that means the program failed at run time.
var gameErrorText = regexp.MustCompile(`(?i)\berror\b|panic|fatal`)

// gamePlayTest plays one game in a new tab and returns its screenshot and
// test status.
func gamePlayTest(b *browserProcess, base, id string) ([]byte, CheckStatus) {
	fail := func(format string, a ...any) CheckStatus {
		return CheckStatus{Status: statusFail, Detail: fmt.Sprintf(format, a...)}
	}
	tab, err := b.browserTabOpen()
	if err != nil {
		return nil, fail("open a tab: %v", err)
	}
	defer b.browserTabClose(tab)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	conn, err := cdpConnect(ctx, tab.URL)
	if err != nil {
		return nil, fail("connect: %v", err)
	}
	defer conn.cdpClose()
	page := &pageDriver{ctx: ctx, conn: conn}
	if err := conn.cdpCall(ctx, "Emulation.setDeviceMetricsOverride", map[string]any{"width": 1280, "height": 1000, "deviceScaleFactor": 1, "mobile": false}, nil); err != nil {
		return nil, fail("viewport: %v", err)
	}
	if err := conn.cdpCall(ctx, "Page.navigate", map[string]any{"url": base + "/index.html?play=" + url.QueryEscape(id)}, nil); err != nil {
		return nil, fail("navigate: %v", err)
	}
	var state string
	if err := page.waitFor("gameBench.state !== 'idle' && gameBench.state !== 'loading'", 120*time.Second); err != nil {
		return nil, fail("the game did not start in 120 s")
	}
	if err := page.evaluate("gameBench.state", &state); err != nil {
		return nil, fail("%v", err)
	}
	if state == "error" {
		var message string
		_ = page.evaluate("gameBench.error", &message)
		return nil, fail("the page could not start the game: %s", message)
	}
	time.Sleep(2 * time.Second)
	var rect struct{ X, Y, Width, Height float64 }
	if err := page.evaluate("(() => { window.scrollTo(0, 0); const r = document.getElementById('screen').getBoundingClientRect(); return {X: r.x, Y: r.y, Width: r.width, Height: r.height}; })()", &rect); err != nil {
		return nil, fail("canvas: %v", err)
	}
	page.inputPlay(rect.X, rect.Y, rect.Width, rect.Height)
	time.Sleep(time.Second)
	shot, err := page.screenshot(rect.X, rect.Y, rect.Width, rect.Height)
	if err != nil {
		return nil, fail("screenshot: %v", err)
	}
	colors, err := pngColors(shot)
	if err != nil {
		return shot, fail("screenshot: %v", err)
	}
	var bench struct {
		State  string `json:"state"`
		Exit   *int   `json:"exit"`
		Output string `json:"output"`
	}
	if err := page.evaluate("({state: gameBench.state, exit: gameBench.exit, output: gameBench.output})", &bench); err != nil {
		return shot, fail("state: %v", err)
	}
	_ = page.evaluate("gameBench.stop().then(() => true)", nil)
	output := textCut(strings.TrimSpace(bench.Output), 1500)
	status := CheckStatus{Status: statusPass, Colors: colors, Detail: output}
	switch {
	case bench.State == "exited" && (bench.Exit == nil || *bench.Exit != 0):
		status.Status, status.Detail = statusFail, fmt.Sprintf("the game ended with status %d\n%s", derefInt(bench.Exit), output)
	case gameErrorText.MatchString(bench.Output):
		status.Status, status.Detail = statusFail, "the game printed an error\n"+output
	case colors < 2:
		status.Status, status.Detail = statusFail, "the screen is one color\n"+output
	}
	return shot, status
}

func derefInt(p *int) int {
	if p == nil {
		return -1
	}
	return *p
}

// pngColors counts the colors of a PNG, up to 256.
func pngColors(b []byte) (int, error) {
	img, err := png.Decode(bytes.NewReader(b))
	if err != nil {
		return 0, err
	}
	seen := map[uint32]bool{}
	bounds := img.Bounds()
	for y := bounds.Min.Y; y < bounds.Max.Y; y += 2 {
		for x := bounds.Min.X; x < bounds.Max.X; x += 2 {
			r, g, bl, _ := img.At(x, y).RGBA()
			seen[(r>>11)<<10|(g>>11)<<5|bl>>11] = true
			if len(seen) >= 256 {
				return len(seen), nil
			}
		}
	}
	return len(seen), nil
}

type pageDriver struct {
	ctx  context.Context
	conn *cdpConnection
}

func (p *pageDriver) evaluate(expression string, result any) error {
	return p.conn.cdpEvaluate(p.ctx, expression, result)
}

func (p *pageDriver) waitFor(expression string, limit time.Duration) error {
	deadline := time.Now().Add(limit)
	for time.Now().Before(deadline) {
		var ok bool
		if err := p.evaluate("Boolean(window.gameBench && ("+expression+"))", &ok); err == nil && ok {
			return nil
		}
		time.Sleep(250 * time.Millisecond)
	}
	return errors.New("timed out")
}

// testKey is a key the test presses: its DOM code and key and the Windows
// virtual key code Chrome wants beside them.
type testKey struct {
	code, key, text string
	virtual         int
	hold            time.Duration
}

// inputPlay clicks the screen, which gives it the keys, then presses the
// keys games use and clicks around, about six seconds in all.
func (p *pageDriver) inputPlay(x, y, width, height float64) {
	p.click(x+width/2, y+height/2)
	keys := []testKey{
		{"ArrowRight", "ArrowRight", "", 39, 400 * time.Millisecond},
		{"ArrowUp", "ArrowUp", "", 38, 300 * time.Millisecond},
		{"Space", " ", " ", 32, 700 * time.Millisecond},
		{"ArrowLeft", "ArrowLeft", "", 37, 300 * time.Millisecond},
		{"ArrowDown", "ArrowDown", "", 40, 200 * time.Millisecond},
		{"Enter", "Enter", "\r", 13, 100 * time.Millisecond},
		{"ArrowUp", "ArrowUp", "", 38, 500 * time.Millisecond},
		{"Space", " ", " ", 32, 200 * time.Millisecond},
	}
	for i, k := range keys {
		p.key(k)
		if i%2 == 1 {
			p.click(x+width*float64(i+1)/10, y+height*0.4)
		}
	}
}

func (p *pageDriver) key(k testKey) {
	down := map[string]any{"type": "keyDown", "code": k.code, "key": k.key, "windowsVirtualKeyCode": k.virtual, "nativeVirtualKeyCode": k.virtual}
	if k.text != "" {
		down["text"] = k.text
	}
	_ = p.conn.cdpCall(p.ctx, "Input.dispatchKeyEvent", down, nil)
	time.Sleep(k.hold)
	_ = p.conn.cdpCall(p.ctx, "Input.dispatchKeyEvent", map[string]any{"type": "keyUp", "code": k.code, "key": k.key, "windowsVirtualKeyCode": k.virtual, "nativeVirtualKeyCode": k.virtual}, nil)
	time.Sleep(150 * time.Millisecond)
}

func (p *pageDriver) click(x, y float64) {
	_ = p.conn.cdpCall(p.ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseMoved", "x": x, "y": y}, nil)
	_ = p.conn.cdpCall(p.ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mousePressed", "x": x, "y": y, "button": "left", "clickCount": 1}, nil)
	time.Sleep(80 * time.Millisecond)
	_ = p.conn.cdpCall(p.ctx, "Input.dispatchMouseEvent", map[string]any{"type": "mouseReleased", "x": x, "y": y, "button": "left", "clickCount": 1}, nil)
	time.Sleep(150 * time.Millisecond)
}

// screenshot captures the rectangle at 800 pixels wide.
func (p *pageDriver) screenshot(x, y, width, height float64) ([]byte, error) {
	var shot struct {
		Data string `json:"data"`
	}
	clip := map[string]any{"x": x, "y": y, "width": width, "height": height, "scale": 800 / width}
	if err := p.conn.cdpCall(p.ctx, "Page.captureScreenshot", map[string]any{"format": "png", "clip": clip}, &shot); err != nil {
		return nil, err
	}
	return base64.StdEncoding.DecodeString(shot.Data)
}

// siteServe serves dir on a free loopback port.
func siteServe(dir string) (string, func(), error) {
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "", nil, err
	}
	files := http.FileServer(http.Dir(dir))
	server := &http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		files.ServeHTTP(w, r)
	}), ReadHeaderTimeout: 10 * time.Second}
	go func() { _ = server.Serve(listener) }()
	return "http://" + listener.Addr().String(), func() { _ = server.Close() }, nil
}

type browserProcess struct {
	cmd     *exec.Cmd
	profile string
	debug   string
	version string
}

// browserStart starts the browser headless with a new profile. WebGL draws
// on the GPU through ANGLE on EGL, as in the playground's browser tests.
func browserStart(binary string) (*browserProcess, error) {
	profile, err := os.MkdirTemp("", "gamebench-profile-")
	if err != nil {
		return nil, err
	}
	cmd := exec.Command(binary, "--headless=new", "--remote-debugging-port=0", "--user-data-dir="+profile,
		"--no-first-run", "--no-default-browser-check", "--disable-extensions", "--window-size=1280,1000",
		"--hide-scrollbars", "--use-angle=gl-egl", "--ignore-gpu-blocklist", "about:blank")
	cmd.Stdout = io.Discard
	cmd.Stderr = io.Discard
	if err := cmd.Start(); err != nil {
		_ = os.RemoveAll(profile)
		return nil, err
	}
	b := &browserProcess{cmd: cmd, profile: profile}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) && b.debug == "" {
		if portFile, err := os.ReadFile(filepath.Join(profile, "DevToolsActivePort")); err == nil {
			if port, _, ok := strings.Cut(string(portFile), "\n"); ok && port != "" {
				b.debug = "http://127.0.0.1:" + port
			}
		}
		time.Sleep(100 * time.Millisecond)
	}
	if b.debug == "" {
		b.browserStop()
		return nil, errors.New("the browser wrote no DevToolsActivePort in 20 s")
	}
	var v struct {
		Browser string `json:"Browser"`
	}
	if err := httpJSON("GET", b.debug+"/json/version", &v); err != nil {
		b.browserStop()
		return nil, err
	}
	b.version = v.Browser
	return b, nil
}

func (b *browserProcess) browserStop() {
	if b.cmd.Process != nil {
		_ = b.cmd.Process.Kill()
		_ = b.cmd.Wait()
	}
	_ = os.RemoveAll(b.profile)
}

type browserTab struct {
	ID  string `json:"id"`
	URL string `json:"webSocketDebuggerUrl"`
}

func (b *browserProcess) browserTabOpen() (*browserTab, error) {
	var t browserTab
	return &t, httpJSON("PUT", b.debug+"/json/new?about:blank", &t)
}

func (b *browserProcess) browserTabClose(t *browserTab) {
	_ = httpJSON("GET", b.debug+"/json/close/"+t.ID, nil)
}

func httpJSON(method, address string, result any) error {
	req, err := http.NewRequest(method, address, nil)
	if err != nil {
		return err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s %s: %s", method, address, resp.Status)
	}
	if result == nil {
		return nil
	}
	return json.NewDecoder(resp.Body).Decode(result)
}
