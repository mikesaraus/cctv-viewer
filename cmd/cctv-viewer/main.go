// Command cctv-viewer is the live-view gateway.
//
//	cctv-viewer serve [flags]     run the gateway and go2rtc
//	cctv-viewer v380-run [flags]  (go2rtc exec: source) run V380Decoder after the camera's rest
package main

import (
	"context"
	"encoding/hex"
	"errors"
	"flag"
	"fmt"
	"io"
	iofs "io/fs"
	"log"
	"net"
	"net/http"
	"net/netip"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"syscall"
	"time"

	"cctv-viewer/internal/atomicfile"
	"cctv-viewer/internal/auth"
	"cctv-viewer/internal/budget"
	"cctv-viewer/internal/config"
	"cctv-viewer/internal/go2rtcconf"
	"cctv-viewer/internal/groups"
	"cctv-viewer/internal/guard"
	"cctv-viewer/internal/holder"
	"cctv-viewer/internal/hub"
	"cctv-viewer/internal/live"
	"cctv-viewer/internal/logfile"
	"cctv-viewer/internal/mask"
	"cctv-viewer/internal/producerwatch"
	"cctv-viewer/internal/reach"
	"cctv-viewer/internal/secrets"
	"cctv-viewer/internal/server"
	"cctv-viewer/internal/site"
	"cctv-viewer/internal/supervisor"
	"cctv-viewer/internal/v380run"
	"cctv-viewer/internal/wsproxy"
	"cctv-viewer/web"
)

const (
	reachEvery   = 60 * time.Second
	reachTimeout = 3 * time.Second
	reachRetry   = 15 * time.Second // cameras not online: a woken V380 is awake ~90 s
	grace        = 60 * time.Second
	restartDelay = 5 * time.Second
	logMaxBytes  = 5 << 20 // the log file moves to .1 at start when bigger
	// restSlack: v380-run's own rest check (it stops go2rtc's instant
	// reconnects) is this much shorter than the hub's -v380-rest, which paces
	// the normal logins, because v380-run records the disconnect only after
	// the decoder's goodbye (patch 0004, up to 3 s) and must not turn away a
	// login the hub has just allowed.
	restSlack = 5 * time.Second
)

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: cctv-viewer serve|v380-run")
		os.Exit(2)
	}
	var err error
	switch os.Args[1] {
	case "serve":
		err = serve(os.Args[2:])
	case "v380-run":
		err = v380Run(os.Args[2:])
	default:
		fmt.Fprintf(os.Stderr, "unknown command %q\n", os.Args[1])
		os.Exit(2)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, mask.String(err.Error()))
		os.Exit(1)
	}
}

func v380Run(args []string) error {
	c, err := v380run.Build(args, os.Environ())
	if err != nil {
		return err
	}
	code, err := v380run.Run(c, os.Stdout, os.Stderr, time.Now)
	if err != nil {
		return err
	}
	if code != 0 {
		os.Exit(code)
	}
	return nil
}

// go2rtcEnv is base (our environment, minus the page secrets) plus only the
// configured cameras' login keys from the secrets file.
func go2rtcEnv(base []string, sec map[string]string, cams []config.Camera) []string {
	return live.Env(base, sec, cams)
}

// prepareRunDir makes sure dir is a private directory: it creates it with
// mode 700, or accepts an existing one only if it already is a directory
// (not a symlink) with mode 700 owned by us. It never changes the mode of a
// directory it did not create.
func prepareRunDir(dir string) error { return atomicfile.EnsureDir(dir) }

// go2rtcTypes are the camera types, each with its own go2rtc (ruling R-S1):
// a save restarts only the go2rtc whose cameras changed.
var go2rtcTypes = []string{"tapo", "v380"}

// go2rtcConfigName is the config file of a camera type's go2rtc.
func go2rtcConfigName(t string) string { return "go2rtc-" + t + ".yaml" }

// writeGo2rtcConfig writes name (mode 600) into dir (see prepareRunDir).
func writeGo2rtcConfig(dir, name string, data []byte) (string, error) {
	if err := prepareRunDir(dir); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "go2rtc-*.yaml") // created 0600
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name())
	if _, err := f.Write(data); err != nil {
		f.Close()
		return "", err
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	p := filepath.Join(dir, name)
	return p, os.Rename(f.Name(), p)
}

// reachTargets maps each camera to the host:port its reach probe connects to.
func reachTargets(cams []config.Camera) map[string]string { return live.Targets(cams) }

// producerWatch returns the supervisor's OnLine (ruling R24): when go2rtc
// reports that a stream's camera source failed, it drops that stream's
// viewers and holder (hub.Drop) and any upstream the proxy still holds, a
// lingering one included (Proxy.Drop), so go2rtc's own reconnect loop stops
// and the viewers come back through the hub's login budget. srcs must be the
// list go2rtc.yaml was rendered from.
func producerWatch(srcs []go2rtcconf.StreamSource, h *hub.Hub, px *wsproxy.Proxy, logf func(format string, args ...any)) func(line string) {
	return producerwatch.New(srcs, func(stream string) {
		h.Drop(stream)
		px.Drop(stream)
	}, logf).OnLine
}

// httpServer is the gateway's HTTP server. IdleTimeout closes idle
// keep-alive connections; there is no ReadTimeout or WriteTimeout, which
// would cut the hijacked stream WebSockets (the proxy bounds its own writes).
func httpServer(h http.Handler, logger *log.Logger) *http.Server {
	return &http.Server{
		Handler:           h,
		ErrorLog:          logger,
		ReadHeaderTimeout: 10 * time.Second,
		IdleTimeout:       120 * time.Second,
	}
}

func absPath(p string) (string, error) {
	if p == "" {
		return "", nil
	}
	return filepath.Abs(p)
}

// resetPassword removes the page password hash so the page offers first-run
// setup again. The session key stays; setup makes a new one.
func resetPassword(secPath string, logf func(string, ...any)) error {
	if _, err := secrets.Update(secPath, nil, []string{"PAGE_PASSWORD_HASH"}); err != nil {
		return fmt.Errorf("reset-password: %w", err)
	}
	logf("page password cleared; open the page to set a new one")
	return nil
}

// migrateConfig makes sure the camera list exists at path. With the default
// path (usingDefault), a missing list is copied once from legacyPath (the
// old ./cameras.conf in the repo) if that exists; otherwise a missing list
// is created empty. An explicit -config path that is missing on an install
// that is already set up (setUp: it has a page password) is refused, as it
// is most likely mistyped. Nothing existing is ever overwritten.
func migrateConfig(path, legacyPath string, usingDefault, setUp bool, logf func(string, ...any)) error {
	if _, err := os.Stat(path); err == nil {
		return nil
	} else if !errors.Is(err, iofs.ErrNotExist) {
		return err
	}
	if !usingDefault && setUp {
		return fmt.Errorf("the camera list %s doesn't exist, but this install is already set up: check -config (to start with an empty list, create the file)", path)
	}
	if err := atomicfile.EnsureDir(filepath.Dir(path)); err != nil {
		return err
	}
	if usingDefault {
		if data, err := os.ReadFile(legacyPath); err == nil {
			if err := atomicfile.Write(path, data); err != nil {
				return err
			}
			logf("moved camera list to %s", path)
			return nil
		} else if !errors.Is(err, iofs.ErrNotExist) {
			return err
		}
	}
	return atomicfile.Write(path, config.Format(nil))
}

// checkSecretsMoved refuses to start an install from before -secrets followed
// -config: its camera list exists at confPath, but its secrets are still at
// the old default legacyPath and none are next to the list (secPath). A new,
// empty secrets file there would offer first-run setup, letting anyone on
// -settings-from choose the page password. A fresh folder (no camera list
// yet) and the default folder itself pass.
func checkSecretsMoved(secPath, confPath, legacyPath string) error {
	if secPath == legacyPath {
		return nil
	}
	for _, c := range []struct {
		path string
		want bool
	}{{secPath, false}, {confPath, true}, {legacyPath, true}} {
		_, err := os.Stat(c.path)
		if err != nil && !errors.Is(err, iofs.ErrNotExist) {
			return err
		}
		if (err == nil) != c.want {
			return nil
		}
	}
	return fmt.Errorf("%s doesn't exist, but %s does: the secrets file now sits next to the camera list. Move it there (mv %q %q), or keep it where it is with -secrets %s",
		secPath, legacyPath, legacyPath, secPath, legacyPath)
}

// goready returns a Deps.Ready that polls go2rtc's /api until it answers 200.
func goready(api string) func(ctx context.Context) error {
	return func(ctx context.Context) error {
		client := &http.Client{Timeout: time.Second}
		for {
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+api+"/api", nil)
			if err != nil {
				return err
			}
			if resp, err := client.Do(req); err == nil {
				resp.Body.Close()
				if resp.StatusCode == http.StatusOK {
					return nil
				}
			}
			select {
			case <-ctx.Done():
				return fmt.Errorf("go2rtc did not answer on %s: %w", api, ctx.Err())
			case <-time.After(100 * time.Millisecond):
			}
		}
	}
}

func serve(args []string) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return run(ctx, args)
}

func run(ctx context.Context, args []string) error {
	flags := flag.NewFlagSet("serve", flag.ExitOnError)
	confPath := flags.String("config", "", "camera list (default ~/.config/cctv-viewer/cameras.conf)")
	layoutsPath := flags.String("layouts", "", "layout groups file, mode 600 (default layouts.json next to the camera list)")
	sitePath := flags.String("site", "", "site name file, mode 600 (default site.json next to the camera list)")
	secPath := flags.String("secrets", "", "secrets file, mode 600 (default secrets.env next to the camera list)")
	listen := flags.String("listen", ":8090", "gateway address")
	go2rtcBin := flags.String("go2rtc", "", "path of the go2rtc binary (required)")
	decoderBin := flags.String("decoder", "", "path of V380Decoder (required if a V380 camera is enabled)")
	go2rtcAPI := flags.String("go2rtc-api", "127.0.0.1:1984", "go2rtc API address")
	go2rtcRTSP := flags.String("go2rtc-rtsp", "127.0.0.1:8554", "go2rtc RTSP address")
	v380API := flags.String("go2rtc-v380-api", "127.0.0.1:1985", "API address of the second go2rtc, the one for V380 cameras")
	logPath := flags.String("log-file", "", "also write the log to this file, mode 600, moved to .1 at start when over 5 MB (default <run dir>/cctv-viewer.log; \"-\" for none)")
	settingsFrom := flags.String("settings-from", "192.168.0.0/24", "networks (besides this machine) that may change settings and run first-run setup, comma list of CIDRs")
	fullFrom := flags.String("full-from", "", "networks (besides this machine) that may use more than the public view, comma list of CIDRs; others get only /public (default: everyone)")
	resetPw := flags.Bool("reset-password", false, "clear the page password so the page offers first-run setup again")
	v380Rest := flags.Duration("v380-rest", 30*time.Second, "how long a V380 camera rests after a disconnect before the next login (V380 cameras wedge on a quick re-login)")
	runDir := flags.String("run-dir", "", "directory (mode 700) for the generated go2rtc configs and the log (default <user cache dir>/cctv-viewer)")
	flags.Parse(args)
	usingDefault := *confPath == ""
	// legacySec: where -secrets defaulted to before it followed -config.
	legacySec := ""
	if home, err := os.UserHomeDir(); err == nil {
		legacySec = filepath.Join(home, ".config", "cctv-viewer", "secrets.env")
	}
	if usingDefault {
		if legacySec == "" {
			return errors.New("cannot find the home directory; pass -config")
		}
		*confPath = filepath.Join(filepath.Dir(legacySec), "cameras.conf")
	}
	secDefault := *secPath == ""
	if secDefault {
		*secPath = filepath.Join(filepath.Dir(*confPath), "secrets.env")
	}
	if *runDir == "" {
		cache, err := os.UserCacheDir()
		if err != nil {
			return fmt.Errorf("cannot find the user cache directory (%v); pass -run-dir", err)
		}
		*runDir = filepath.Join(cache, "cctv-viewer")
	}

	// The log goes to stderr and to a private file the agent can read
	// later; our own lines go through the mask too, like go2rtc's.
	var sink io.Writer = os.Stderr
	if *logPath == "" {
		*logPath = filepath.Join(*runDir, "cctv-viewer.log")
	}
	if *logPath != "-" {
		if filepath.Dir(*logPath) == *runDir {
			if err := prepareRunDir(*runDir); err != nil {
				return fmt.Errorf("run dir: %w", err)
			}
		}
		lf, err := logfile.Open(*logPath, logMaxBytes)
		if err != nil {
			return fmt.Errorf("log file: %w", err)
		}
		defer lf.Close()
		sink = io.MultiWriter(os.Stderr, lf)
	}
	sink = logfile.Locked(sink)
	logOut := mask.NewWriter(sink, nil)
	defer logOut.Close()
	logger := log.New(logOut, "", log.LstdFlags)
	log.SetOutput(logOut)

	allowFrom, err := server.ParsePrefixes(*settingsFrom)
	if err != nil {
		return fmt.Errorf("-settings-from: %w", err)
	}
	var fullNets []netip.Prefix // nil: no limit
	if strings.TrimSpace(*fullFrom) != "" {
		if fullNets, err = server.ParsePrefixes(*fullFrom); err != nil {
			return fmt.Errorf("-full-from: %w", err)
		}
	}
	if *go2rtcBin == "" {
		return errors.New("serve: -go2rtc is required")
	}
	gBin, err := absPath(*go2rtcBin)
	if err != nil {
		return err
	}
	dBin, err := absPath(*decoderBin)
	if err != nil {
		return err
	}

	if secDefault && legacySec != "" {
		if err := checkSecretsMoved(*secPath, *confPath, legacySec); err != nil {
			return fmt.Errorf("secrets: %w", err)
		}
	}
	sec, err := secrets.EnsureFile(*secPath)
	if err != nil {
		return fmt.Errorf("secrets: %w", err)
	}
	if *resetPw {
		if err := resetPassword(*secPath, logger.Printf); err != nil {
			return err
		}
		if sec, err = secrets.Load(*secPath); err != nil {
			return fmt.Errorf("secrets: %w", err)
		}
	}
	if err := migrateConfig(*confPath, "cameras.conf", usingDefault, sec["PAGE_PASSWORD_HASH"] != "", logger.Printf); err != nil {
		return fmt.Errorf("config: %w", err)
	}
	raw, err := os.ReadFile(*confPath)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	allCams, err := config.Load(*confPath)
	if err != nil {
		return fmt.Errorf("config: %w", err)
	}
	for _, c := range config.Enabled(allCams) {
		if c.Type == "v380" && dBin == "" {
			return fmt.Errorf("serve: camera %s is a V380: -decoder is required", c.ID)
		}
	}

	key, err := hex.DecodeString(sec["SESSION_KEY"])
	if err != nil {
		return errors.New("secrets: SESSION_KEY is not hex")
	}
	saveAuth := func(hash string, key []byte) error {
		_, err := secrets.Update(*secPath, map[string]string{
			"PAGE_PASSWORD_HASH": hash,
			"SESSION_KEY":        hex.EncodeToString(key),
		}, nil)
		return err
	}
	a, err := auth.New(sec["PAGE_PASSWORD_HASH"], key, saveAuth, time.Now)
	if err != nil {
		return err
	}
	a.Logf = logger.Printf

	self, err := os.Executable()
	if err != nil {
		return err
	}
	if self, err = filepath.EvalSymlinks(self); err != nil {
		return err
	}
	stateDir, err := filepath.Abs(*runDir) // go2rtc's exec: sources need an absolute path
	if err != nil {
		return err
	}
	// Two go2rtc (ruling R-S1): the Tapo one serves RTSP for local players;
	// the V380 one only runs the decoders, and logs their stderr.
	gOpts := map[string]go2rtcconf.Options{
		"tapo": {APIListen: *go2rtcAPI, RTSPListen: *go2rtcRTSP, SelfBin: self, DecoderBin: dBin},
		"v380": {APIListen: *v380API, SelfBin: self, DecoderBin: dBin, ExecTrace: true, StateDir: stateDir, Rest: max(*v380Rest-restSlack, 0)},
	}
	apis := map[string]string{"tapo": *go2rtcAPI, "v380": *v380API}
	snap, err := live.Build(allCams, sec, os.Environ(), gOpts)
	if err != nil {
		return err
	}
	snap.Comments = config.HasComments(raw)
	confFiles := map[string]string{}
	for _, t := range go2rtcTypes {
		if confFiles[t], err = writeGo2rtcConfig(*runDir, go2rtcConfigName(t), snap.Parts[t].YAML); err != nil {
			return fmt.Errorf("run dir: %w", err)
		}
	}
	os.Remove(filepath.Join(*runDir, "go2rtc.yaml")) // the single config of older versions
	if _, err := iofs.Stat(web.Dist, "index.html"); err != nil {
		logger.Printf("warning: frontend not built (web/dist has no index.html); run scripts/build.sh")
	}

	// The hub, guard and proxy outlive reloads and look streams up in the
	// manager's current snapshot; lm is set before anything is served.
	var lm *live.Manager
	lookup := func(stream string) (string, bool) { return lm.Lookup(stream) }
	// apiFor is the go2rtc serving stream.
	apiFor := func(stream string) string {
		if lm.TypeOf(stream) == "v380" {
			return *v380API
		}
		return *go2rtcAPI
	}
	var g *guard.Guard
	hold := func(ctx context.Context, stream string) error {
		return holder.MSE(apiFor(stream), g, lookup)(ctx, stream)
	}
	h := hub.New(budget.New(20*time.Second, 10*time.Minute, 6, time.Now), hold, grace, time.Now)
	h.Logf = logger.Printf
	h.RestFor = func(stream string) time.Duration {
		if lm.TypeOf(stream) == "v380" {
			return *v380Rest
		}
		return 0
	}
	g = guard.New(h, logger.Printf)
	ws := wsproxy.New(apiFor, h, g, lookup).(*wsproxy.Proxy)
	ws.Logf = logger.Printf
	watcher := producerwatch.New(snap.Sources, func(stream string) {
		h.Drop(stream)
		ws.Drop(stream)
	}, logger.Printf)
	rm := reach.New(snap.Targets(), reachEvery, reachTimeout, (&net.Dialer{}).DialContext)
	rm.Retry = reachRetry
	sups := map[string]*supervisor.Supervisor{}
	engines := map[string]*live.EngineDeps{}
	for _, t := range go2rtcTypes {
		sups[t] = &supervisor.Supervisor{
			Bin: gBin, ConfigPath: confFiles[t],
			Env: snap.Parts[t].Env,
			// Masked by the supervisor. The V380 decoder's per-packet
			// "[FRAME] unknown type" notes are left out (thousands a minute).
			Out: logfile.PrefixFilter(sink, "[go2rtc-"+t+"] ", v380run.FrameNoise),
			// Ruling R7: login rejections come from WebSocket frames (the
			// guard). Ruling R24: a failed running source shows only in the
			// log. Stream names are unique across both go2rtc.
			OnLine:       watcher.OnLine,
			RestartDelay: restartDelay,
		}
		engines[t] = &live.EngineDeps{Opts: gOpts[t], YAMLPath: confFiles[t], Engine: sups[t], Ready: goready(apis[t])}
	}
	lm = live.New(live.Deps{
		ConfPath: *confPath, SecPath: *secPath, Engines: engines,
		BaseEnv: os.Environ(), Hub: h, Proxy: ws, Unblock: h, Reach: rm, Watch: watcher,
		Logf: logger.Printf,
	}, snap, sec)
	// A previous run (or its go2rtc) may have cut a V380 connection moments
	// ago: rest those cameras before the first login.
	for _, src := range snap.Sources {
		h.Rest(src.Stream)
	}

	ln, err := net.Listen("tcp", *listen)
	if err != nil {
		return err
	}
	ctx, stop := context.WithCancel(ctx)
	defer stop()

	var wg sync.WaitGroup
	wg.Go(func() { rm.Run(ctx) })
	var supErrMu sync.Mutex
	var supErr error
	for _, t := range go2rtcTypes {
		wg.Go(func() {
			if err := sups[t].Run(ctx); err != nil {
				supErrMu.Lock()
				supErr = errors.Join(supErr, fmt.Errorf("go2rtc-%s: %w", t, err))
				supErrMu.Unlock()
				stop() // a go2rtc cannot start: shut down
			}
		})
	}

	if *layoutsPath == "" {
		*layoutsPath = filepath.Join(filepath.Dir(*confPath), "layouts.json")
	}
	if *sitePath == "" {
		*sitePath = filepath.Join(filepath.Dir(*confPath), "site.json")
	}
	st := site.Open(*sitePath)
	if st.Warn != nil {
		logger.Printf("site name: %v; using %q (the file is replaced when the name is saved)", st.Warn, site.DefaultName)
	}
	gs, err := groups.Open(*layoutsPath)
	if err != nil {
		return err
	}
	if gs.Warn != nil {
		logger.Printf("layouts: %v; starting with no layout groups (the file is replaced on the next layout change)", gs.Warn)
	}
	server.PruneLayouts(lm, gs, logger.Printf)

	srv := httpServer(server.New(server.Deps{
		Live: lm, SettingsFrom: allowFrom, FullFrom: fullNets, Logf: logger.Printf,
		Auth: a, Hub: h, Reach: rm, WS: ws, Static: web.Dist, Groups: gs, Site: st, PublicWS: ws,
	}), logger)
	go func() {
		<-ctx.Done()
		sctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = srv.Shutdown(sctx)
	}()
	logger.Printf("cctv-viewer: %d cameras (%d active), listening on %s; go2rtc-tapo on %s, go2rtc-v380 on %s", len(snap.Cams), len(snap.Active), ln.Addr(), *go2rtcAPI, *v380API)
	if *logPath != "-" {
		logger.Printf("log file: %s", *logPath)
	}
	if a.SetupNeeded() {
		host := *listen
		if strings.HasPrefix(host, ":") {
			host = "localhost" + host
		}
		logger.Printf("open http://%s to set the page password", host)
	}
	err = srv.Serve(ln)
	stop()
	wg.Wait()
	if supErr != nil {
		return supErr
	}
	if errors.Is(err, http.ErrServerClosed) {
		return nil
	}
	return err
}
