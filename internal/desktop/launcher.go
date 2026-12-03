package desktop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	goruntime "runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/coste360/arenile/internal/app"
	"github.com/coste360/arenile/internal/clock"
	"github.com/coste360/arenile/internal/config"
	"github.com/coste360/arenile/internal/crypto"
	"github.com/coste360/arenile/internal/desktop/control"
	"github.com/coste360/arenile/internal/domain/update"
	"github.com/coste360/arenile/internal/store"
	"github.com/coste360/arenile/internal/updates"
)

// Mode is the desktop app mode chosen at first start (spec 29.1).
type Mode string

// Modes.
const (
	// ModeLocal runs the internal server (all-in-one, no internet needed).
	ModeLocal Mode = "local"
	// ModeRemote connects to an existing instance with a device token and
	// runs the fiscal bridge agent; no internal server.
	ModeRemote Mode = "remote"
)

// Tray menu item identifiers (MenuItem.ID).
const (
	MenuOpen      = "open"
	MenuBrowser   = "browser"
	MenuBackup    = "backup"
	MenuDataDir   = "data_dir"
	MenuAutostart = "autostart"
	MenuLAN       = "lan"
	MenuLANQR     = "lan_qr"
	MenuRestore   = "restore"
	MenuRecover   = "reset_password"
	MenuUpdates   = "check_updates"
	MenuAbout     = "about"
	MenuQuit      = "quit"
)

// Panel pages opened by the tray menu and by a click on a notification
// (PageNotifier).
const (
	// PageAbout is "Versione e aggiornamenti" (Informazioni su Arenile).
	PageAbout = "/admin/informazioni"
	// PageDesktop is the desktop settings page (backups, restore).
	PageDesktop = "/admin/desktop"
	// PageLAN is the local network page (QR code).
	PageLAN = "/admin/rete-locale"
)

// MenuItem is an entry of the tray menu (labels from T: Italian source,
// English when the OS language is English, see DetectLocale).
type MenuItem struct {
	ID       string // one of the Menu* constants
	Label    string
	Checked  bool
	Checkbox bool
	Disabled bool
	OnClick  func()
}

// UI is the port to the system tray / window (adapter in cmd/arenile-desktop:
// systray behind the "desktop" build tag, a headless adapter otherwise).
type UI interface {
	// Run shows the tray icon with the menu and blocks until Quit or ctx is
	// done. The launcher calls it on the goroutine that called Launcher.Run
	// (the main thread: required by the macOS status bar).
	Run(ctx context.Context, menu []MenuItem) error
	// SetMenu replaces the menu (e.g. after toggling LAN mode).
	SetMenu(menu []MenuItem)
	// OpenURL shows the panel: in the app window (shell build, local and
	// LAN mode; spec 29.1) or in the default browser (headless and tray-only
	// builds, Linux). It may be called before Run.
	OpenURL(url string) error
	// OpenFolder opens a folder in the file manager.
	OpenFolder(path string) error
	// Notify shows a system notification.
	Notify(title, message string)
	// Quit ends Run.
	Quit()
}

// PageNotifier is implemented by UIs whose notifications can be clicked
// (native notifications on macOS): a click shows the panel at url (an
// absolute panel URL, e.g. the "Versione e aggiornamenti" page for a new
// version). Other UIs get Notify; their notifications open nothing.
type PageNotifier interface {
	NotifyPage(title, message, url string)
}

// BrowserOpener is implemented by UIs that show the panel in their own
// window (shell build): the menu then also offers "Apri nel browser", and a
// second launch that cannot reach the running instance falls back to the
// browser instead of a window it cannot open.
type BrowserOpener interface {
	OpenInBrowser(url string) error
}

// LANDeps are given to the LAN adapter factory (Options.NewLAN).
type LANDeps struct {
	DataDir string
	// Serve serves the panel of the running app on ln until stop is called
	// or the app stops (App.ServeListener of the current app instance).
	Serve func(ln net.Listener) (stop func(context.Context) error)
	Log   *slog.Logger
}

// RemoteMode is the port to the remote mode (internal/desktop/remote): when
// the operator chose it, the launcher runs it instead of the local server.
type RemoteMode interface {
	Configured(dataDir string) bool
	Run(ctx context.Context, ui UI, dataDir string, log *slog.Logger) error
}

// StartInfo describes a started local server (Options.OnReady, tests).
type StartInfo struct {
	DataDir string
	BaseURL string
	// OpenURL is the page opened in the browser: /admin/ or, while no
	// owner exists, /admin/first-run#token=<one-time token>.
	OpenURL string
	Runtime *Runtime
}

// Options configure the Launcher.
type Options struct {
	Version string
	// DataDir overrides the per-OS data directory (tests, portable installs).
	DataDir string
	// Log overrides the logger (tests). By default the launcher logs JSON to
	// <data dir>/logs/arenile-desktop.log (rotated) and to Console.
	Log     *slog.Logger
	Console io.Writer
	// GOOS overrides runtime.GOOS (tests).
	GOOS  string
	Clock clock.Clock
	// SecretStores override the keyring + file chain (tests).
	SecretStores []SecretStore
	// Autostart overrides the per-OS autostart strategy (tests).
	Autostart Autostart
	// NewLAN builds the LAN mode adapter (internal/desktop/lan); nil hides
	// the LAN menu entry.
	NewLAN func(LANDeps) LANMode
	// Remote is the remote mode (internal/desktop/remote), optional.
	Remote RemoteMode
	// UpdateURL and HTTPClient configure the update check of the core
	// (ADR 0025, on by default, setting update_check). UpdateURL defaults
	// to ARENILE_UPDATE_URL, then updates.DefaultURL.
	UpdateURL  string
	HTTPClient *http.Client
	// UpdateCheckEnvOff turns the update check off whatever the setting
	// (ARENILE_UPDATE_CHECK=false in the environment: acceptance runs).
	UpdateCheckEnvOff bool
	// ScheduleTick drives the backup scheduler (tests).
	ScheduleTick <-chan time.Time
	// OnReady is called once the local server listens (tests).
	OnReady func(StartInfo)
}

// Launcher runs the desktop edition:
//
//	local:  data dir -> instance lock -> secret key (keyring, file fallback)
//	        -> config (127.0.0.1:<free port>, SQLite, auto-migrate)
//	        -> app.New(cfg, app.WithDesktop(runtime)) -> serve -> open
//	        /admin/ (or /admin/first-run#token=... when no users exist)
//	        -> tray menu, daily/exit backups, LAN listener on demand,
//	        restore = stop, replace the database, start again.
//	remote: delegated to Options.Remote.
type Launcher struct {
	o Options

	log     *slog.Logger
	dataDir string
	ui      UI
	rt      *Runtime
	cfg     config.Config
	// base is the loopback base URL (fixed for the life of the launcher:
	// the port does not change on restarts, so it is read without locks).
	base string
	// port and key build cfg again on every restart (configuration changes).
	port int
	key  []byte
	keys *crypto.KeyRing

	mu       sync.Mutex
	srv      *server
	setupURL string // first-run URL while no owner exists
	fatal    error
	activate *ActivationServer
	// notifiedVersion is the last version shown in a native update
	// notification, also kept in notify-state.json (NotifyState) so that
	// neither a restart of the core (restore) nor of the app repeats it.
	notifyMu        sync.Mutex
	notifiedVersion string
	// manualCheck counts the running "Verifica aggiornamenti": their own
	// result notification replaces the automatic one.
	manualCheck atomic.Int32
}

// notifyUpdate shows the native notification of a new version at most
// once per version and installation: the last announced version is kept
// in the data dir; only a newer one is announced again.
func (l *Launcher) notifyUpdate(latest string) {
	if l.markUpdateNotified(latest) && l.ui != nil && l.manualCheck.Load() == 0 {
		l.notifyPage(T("notify.update", latest), PageAbout)
	}
}

// markUpdateNotified records latest as announced and reports whether it
// was not announced before (newer than the last announced version).
func (l *Launcher) markUpdateNotified(latest string) bool {
	l.notifyMu.Lock()
	defer l.notifyMu.Unlock()
	last := l.notifiedVersion
	if st := LoadNotifyState(l.dataDir); last == "" || (st.UpdateNotified != "" && updates.CompareVersions(st.UpdateNotified, last) > 0) {
		last = st.UpdateNotified
	}
	if last != "" && updates.CompareVersions(latest, last) <= 0 {
		return false
	}
	l.notifiedVersion = latest
	if err := SaveNotifyState(l.dataDir, NotifyState{UpdateNotified: latest}); err != nil && l.log != nil {
		l.log.Warn("desktop: update notification state not saved", slog.String("error", err.Error()))
	}
	return true
}

// notifyPage shows a notification that, when clicked (PageNotifier),
// opens the panel at page (a path such as PageAbout); "" just shows it.
func (l *Launcher) notifyPage(message, page string) {
	if pn, ok := l.ui.(PageNotifier); ok && page != "" && l.base != "" {
		pn.NotifyPage("Arenile", message, l.base+page)
		return
	}
	l.ui.Notify("Arenile", message)
}

// checkUpdatesNow is "Verifica aggiornamenti" of the tray and app menus:
// the check runs at once (debounced by the update service) and the result
// is a notification; a new version opens "Versione e aggiornamenti" when
// the notification is clicked.
func (l *Launcher) checkUpdatesNow() {
	l.mu.Lock()
	srv := l.srv
	l.mu.Unlock()
	if srv == nil || srv.app.Updates == nil {
		return
	}
	l.manualCheck.Add(1)
	st := srv.app.Updates.Check(context.Background())
	l.manualCheck.Add(-1)
	msg, page := UpdateCheckMessage(st)
	if st.UpdateAvailable {
		l.markUpdateNotified(st.Latest)
	}
	l.notifyPage(msg, page)
}

// UpdateCheckMessage is the notification of a manual update check and the
// page its click opens (pure).
func UpdateCheckMessage(st update.Status) (message, page string) {
	switch {
	case st.State == update.StateDisabled && !st.CheckEnabled:
		return T("notify.update_disabled"), PageDesktop
	case st.State == update.StateDisabled:
		return T("notify.update_dev", st.Current), PageAbout
	case st.UpdateAvailable:
		return T("notify.update", st.Latest), PageAbout
	case st.State == update.StateUnavailable || st.Latest == "":
		return T("notify.update_unavailable"), PageAbout
	default:
		return T("notify.update_none", st.Current), PageAbout
	}
}

// NewLauncher returns a Launcher.
func NewLauncher(o Options) *Launcher {
	if o.GOOS == "" {
		o.GOOS = goruntime.GOOS
	}
	if o.Clock == nil {
		o.Clock = clock.System{}
	}
	if o.Version == "" {
		o.Version = "dev"
	}
	if o.UpdateURL == "" {
		o.UpdateURL = os.Getenv(config.EnvUpdateURL)
	}
	o.UpdateURL = UpdateURL(o.UpdateURL)
	if !o.UpdateCheckEnvOff {
		o.UpdateCheckEnvOff = UpdateCheckOff(os.Getenv(config.EnvUpdateCheck))
	}
	return &Launcher{o: o}
}

// Run blocks until the user quits from the UI or ctx is cancelled. A
// second launch on the same data directory opens the panel of the running
// one and returns nil.
func (l *Launcher) Run(ctx context.Context, ui UI) error {
	dataDir, err := l.resolveDataDir()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dataDir, 0o700); err != nil {
		return fmt.Errorf("desktop: data dir: %w", err)
	}
	log, closeLog, err := l.logger(dataDir)
	if err != nil {
		return err
	}
	defer closeLog()
	l.log, l.dataDir, l.ui = log, dataDir, ui

	lock, err := AcquireInstanceLock(dataDir)
	if errors.Is(err, ErrAlreadyRunning) {
		return l.activateRunning(ctx)
	}
	if err != nil {
		return err
	}
	defer func() { _ = lock.Release() }()

	if l.o.Remote != nil && l.o.Remote.Configured(dataDir) {
		log.Info("arenile desktop: remote mode")
		return l.o.Remote.Run(ctx, ui, dataDir, log)
	}
	return l.runLocal(ctx)
}

func (l *Launcher) resolveDataDir() (string, error) {
	if l.o.DataDir != "" {
		return filepath.Abs(l.o.DataDir)
	}
	home, _ := os.UserHomeDir()
	return DataDir(l.o.GOOS, os.Getenv, home)
}

func (l *Launcher) logger(dataDir string) (*slog.Logger, func(), error) {
	if l.o.Log != nil {
		return l.o.Log, func() {}, nil
	}
	rf, err := OpenRotatingFile(filepath.Join(dataDir, "logs", LogFileName), DefaultLogMaxBytes, DefaultLogKeep)
	if err != nil {
		return nil, nil, fmt.Errorf("desktop: log file: %w", err)
	}
	var w io.Writer = rf
	if l.o.Console != nil {
		w = io.MultiWriter(rf, l.o.Console)
	}
	return app.NewLogger(w, slog.LevelInfo), func() { _ = rf.Close() }, nil
}

// activateRunning opens the panel of the instance that holds the lock.
func (l *Launcher) activateRunning(ctx context.Context) error {
	l.log.Info("arenile desktop: already running, opening its panel")
	deadline := time.Now().Add(15 * time.Second)
	for {
		info, err := ReadInstanceInfo(l.dataDir)
		if err == nil && info.BaseURL != "" {
			if info.ActivateAddr != "" {
				err := SendActivation(ctx, info.ActivateAddr, info.ActivateToken)
				if err == nil {
					return nil
				}
				l.log.Warn("desktop activation not delivered, opening the panel", slog.String("error", err.Error()))
			}
			target := info.OpenURL
			if target == "" {
				target = info.BaseURL + "/admin/"
			}
			if b, ok := l.ui.(BrowserOpener); ok {
				return b.OpenInBrowser(target)
			}
			return l.ui.OpenURL(target)
		}
		if time.Now().After(deadline) {
			return ErrAlreadyRunning
		}
		select {
		case <-ctx.Done():
			return nil
		case <-time.After(300 * time.Millisecond):
		}
	}
}

// DesktopConfig is the core configuration of the desktop edition (pure
// apart from config.Parse): loopback HTTP on port, SQLite in dataDir,
// automatic migrations, no telemetry. It is parsed from a fixed map, not
// from the process environment, so the desktop behaves the same on every
// PC. ARENILE_EDITION=desktop is the loopback profile of the core: cookies
// without the Secure attribute on http://127.0.0.1 (browsers would drop
// them, Safari first) while TLS requests on the LAN listener still get it
// (middleware.CookieSecure). ARENILE_DEV stays false: no development
// behaviour ever ships on a desktop install.
//
// overrides are the entries of the configuration edited from the panel
// (Overrides, ADR 0031): only the keys of the closed list are taken, and
// the fixed profile keys always win.
func DesktopConfig(dataDir string, port int, secretKey []byte, updateURL string, overrides map[string]string) (config.Config, error) {
	addr := net.JoinHostPort("127.0.0.1", strconv.Itoa(port))
	env := map[string]string{}
	for k, v := range overrides {
		if _, ok := overrideKeys[k]; ok {
			env[k] = v
		}
	}
	if _, ok := env[config.EnvLogLevel]; !ok {
		env[config.EnvLogLevel] = "info"
	}
	maps.Copy(env, map[string]string{
		config.EnvAddr:        addr,
		config.EnvBaseURL:     "http://" + addr,
		config.EnvDataDir:     dataDir,
		config.EnvSecretKey:   base64.StdEncoding.EncodeToString(secretKey),
		config.EnvAutoMigrate: "true",
		config.EnvTelemetry:   "false",
		config.EnvEdition:     config.EditionDesktop,
		// The update check itself is the update_check setting (ADR 0025).
		config.EnvUpdateURL: updateURL,
	})
	return config.Parse(func(k string) (string, bool) { v, ok := env[k]; return v, ok })
}

// UpdateURL returns u when it is an absolute http(s) URL, otherwise the
// default (pure): a wrong ARENILE_UPDATE_URL must never stop the app.
func UpdateURL(u string) string {
	p, err := url.Parse(strings.TrimSpace(u))
	if err != nil || (p.Scheme != "http" && p.Scheme != "https") || p.Host == "" {
		return updates.DefaultURL
	}
	return strings.TrimSpace(u)
}

// UpdateCheckOff reports whether an ARENILE_UPDATE_CHECK value turns the
// update check off (pure; unset or unparsable keeps the setting in charge).
func UpdateCheckOff(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "no", "off":
		return true
	}
	return false
}

func (l *Launcher) secretStores() []SecretStore {
	if l.o.SecretStores != nil {
		return l.o.SecretStores
	}
	return []SecretStore{NewKeyringSecretStore(l.dataDir), FileSecretStore{Path: filepath.Join(l.dataDir, "secret.key")}}
}

func (l *Launcher) autostart() Autostart {
	if l.o.Autostart != nil {
		return l.o.Autostart
	}
	exe, err := os.Executable()
	if err != nil {
		return nil
	}
	if r, err := filepath.EvalSymlinks(exe); err == nil {
		exe = r
	}
	home, _ := os.UserHomeDir()
	a, err := NewAutostart(l.o.GOOS, home, exe, AutostartArgs(l.o.DataDir), os.Getenv, nil)
	if err != nil {
		l.log.Warn("desktop autostart unavailable", slog.String("error", err.Error()))
		return nil
	}
	return a
}

func (l *Launcher) runLocal(ctx context.Context) error {
	log := l.log
	dbPath := filepath.Join(l.dataDir, "arenile.db")
	_, statErr := os.Stat(dbPath)
	key, source, err := ResolveSecretKey(ctx, statErr == nil, l.secretStores()...)
	if err != nil {
		switch {
		case errors.Is(err, ErrSecretStoreUnavailable):
			l.ui.Notify("Arenile", T("notify.keyring_locked"))
		case errors.Is(err, ErrSecretKeyMissing):
			l.ui.Notify("Arenile", T("notify.key_missing"))
		}
		return err
	}
	log.Info("arenile desktop: secret key ready", slog.String("store", source))

	st := loadState(l.dataDir)
	port, err := ReserveLoopbackPort(st.Port)
	if err != nil {
		return err
	}
	if st.Port != port {
		st.Port = port
		if err := saveState(l.dataDir, st); err != nil {
			log.Warn("desktop state not saved", slog.String("error", err.Error()))
		}
	}
	l.port, l.key = port, key
	if l.keys, err = crypto.NewKeyRing(key); err != nil {
		return fmt.Errorf("desktop: secret key: %w", err)
	}
	var configDropped bool
	if l.cfg, configDropped, err = l.buildConfig(); err != nil {
		return err
	}
	l.base = l.cfg.BaseURL

	deps := RuntimeDeps{
		Keys:              l.keys,
		OpenRecovery:      l.openRecovery,
		DataDir:           l.dataDir,
		Backuper:          &Backuper{DBPath: l.cfg.SQLitePath(), Clock: l.o.Clock, Log: log},
		Clock:             l.o.Clock,
		Log:               log,
		Autostart:         l.autostart(),
		OnSettingsChanged: func(control.Settings) { l.refreshMenu() },
		OnSetupCompleted:  l.setupCompleted,
	}
	if l.o.NewLAN != nil {
		deps.LAN = l.o.NewLAN(LANDeps{DataDir: l.dataDir, Serve: l.serveOnCurrent, Log: log})
	}
	l.rt = NewRuntime(deps)

	// A second launch shows this panel (window to the front) instead of
	// starting again; without the listener it opens the browser.
	if as, err := ListenActivation(func() { _ = l.ui.OpenURL(l.panelURL()) }); err != nil {
		log.Warn("desktop activation listener not started", slog.String("error", err.Error()))
	} else {
		l.activate = as
		defer func() { _ = as.Close() }()
	}

	if err := l.start(ctx); err != nil {
		return err
	}
	if configDropped {
		// The saved configuration (desktop-config.json) was rejected: the
		// server runs without it, and the operator must know (INV-108).
		l.notifyConfigurationIgnored()
	}
	settings, _ := l.rt.Settings(ctx)
	if settings.LANEnabled {
		if err := l.rt.StartLAN(ctx, settings.LANPort); err != nil {
			log.Warn("desktop LAN mode not started", slog.String("error", err.Error()))
			l.notifyPage(T("notify.lan_not_started"), PageDesktop)
		} else {
			l.warnCertRenewal()
		}
	}
	if err := l.ui.OpenURL(l.panelURL()); err != nil {
		log.Warn("desktop browser not opened", slog.String("error", err.Error()))
	}
	if l.o.OnReady != nil {
		l.o.OnReady(StartInfo{DataDir: l.dataDir, BaseURL: l.base, OpenURL: l.panelURL(), Runtime: l.rt})
	}

	bgCtx, stopBg := context.WithCancel(ctx)
	var wg sync.WaitGroup
	wg.Go(func() {
		sched := &Scheduler{Runtime: l.rt, Clock: l.o.Clock, Log: log, Tick: l.o.ScheduleTick, OnFailure: func(error) {
			l.notifyPage(T("notify.daily_backup_fail"), PageDesktop)
		}}
		_ = sched.Run(bgCtx)
	})
	wg.Go(func() { l.supervise(bgCtx) })
	uiDone := make(chan struct{})
	go func() {
		select {
		case <-ctx.Done():
			l.ui.Quit()
		case <-uiDone:
		}
	}()

	uiErr := l.ui.Run(ctx, l.menu())
	close(uiDone)
	stopBg()
	wg.Wait()
	l.shutdown()
	l.mu.Lock()
	fatal := l.fatal
	l.mu.Unlock()
	return errors.Join(fatal, uiErr)
}

// buildConfig is the core configuration of this start: the fixed profile
// plus the configuration saved from the panel (ADR 0031). A configuration
// file that cannot be read or applied is logged and ignored, so a damaged
// file never keeps the app from starting (the panel can save it again);
// dropped reports that case, so the caller does not present the saved
// configuration as applied.
func (l *Launcher) buildConfig() (cfg config.Config, dropped bool, err error) {
	var overrides map[string]string
	saved, err := LoadConfiguration(l.dataDir)
	if err == nil {
		overrides, err = Overrides(saved, l.keys)
	}
	if err != nil {
		l.log.Warn("desktop configuration ignored", slog.String("error", err.Error()))
		overrides, dropped = nil, true
	}
	cfg, err = DesktopConfig(l.dataDir, l.port, l.key, l.o.UpdateURL, overrides)
	if err != nil && overrides != nil {
		l.log.Warn("desktop configuration rejected by the core, ignored", slog.String("error", redactConfigError(err)))
		dropped = true
		cfg, err = DesktopConfig(l.dataDir, l.port, l.key, l.o.UpdateURL, nil)
	}
	if err != nil {
		return config.Config{}, dropped, err
	}
	// The update_check setting decides; the environment can only turn it off.
	cfg.UpdateCheck = !l.o.UpdateCheckEnvOff
	return cfg, dropped, nil
}

// redactConfigError keeps only the names of the rejected variables: a
// config.Parse message never echoes values today, but the SMTP URL carries
// the password, so nothing else is logged.
func redactConfigError(err error) string {
	var names []string
	for k := range overrideKeys {
		if strings.Contains(err.Error(), k) {
			names = append(names, k)
		}
	}
	if len(names) == 0 {
		return "invalid configuration"
	}
	slices.Sort(names)
	return "invalid: " + strings.Join(names, ", ")
}

// openRecovery implements RuntimeDeps.OpenRecovery: the recovery page in
// the app window (or the browser), with the token in the fragment.
func (l *Launcher) openRecovery(token string) error {
	return l.ui.OpenURL(l.base + PageRecover + "#token=" + token)
}

// requestRecovery is "Reimposta password…" of the tray menu: a local
// action of who sits at the PC, so the rate limit of the HTTP request does
// not apply.
func (l *Launcher) requestRecovery() {
	if err := l.rt.OpenPasswordRecovery(); err != nil {
		l.log.Warn("desktop password recovery not opened", slog.String("error", err.Error()))
	}
}

// notifyConfigurationIgnored tells that the server runs without the saved
// configuration (unreadable, or rejected by the core) and opens the
// desktop settings, where it can be saved again.
func (l *Launcher) notifyConfigurationIgnored() {
	l.notifyPage(T("notify.configuration_ignored"), PageDesktop)
}

// server is one running app instance.
type server struct {
	app      *app.App
	cancel   context.CancelFunc
	exited   chan struct{}
	err      error
	stopping atomic.Bool
}

func (s *server) stop() error {
	s.stopping.Store(true)
	s.cancel()
	<-s.exited
	return s.err
}

// start builds and serves a new app instance (first start and after a
// restore) and refreshes the first-run state.
func (l *Launcher) start(ctx context.Context) error {
	a, err := app.New(l.cfg,
		app.WithDesktop(l.rt), app.WithLogger(l.log), app.WithVersion(l.o.Version),
		app.WithClock(l.o.Clock), app.WithoutSignalHandling(),
		app.WithUpdateHTTPClient(l.o.HTTPClient), app.WithUpdateNotifier(l.notifyUpdate))
	if err != nil {
		return fmt.Errorf("desktop: start the server: %w", err)
	}
	hasUsers, err := store.HasUsers(ctx, a.DB())
	if err != nil {
		_ = a.Close()
		return err
	}
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	s := &server{app: a, cancel: cancel, exited: make(chan struct{})}
	go func() {
		s.err = a.Run(runCtx)
		close(s.exited)
	}()
	select {
	case <-a.Ready():
	case <-s.exited:
		cancel()
		return fmt.Errorf("desktop: start the server: %w", s.err)
	}
	var setupURL string
	if !hasUsers {
		tok, err := NewSetupToken()
		if err != nil {
			_ = s.stop()
			return err
		}
		l.rt.SetSetupToken(tok)
		setupURL = l.base + "/admin/first-run#token=" + tok.Value()
	} else {
		l.rt.SetSetupToken(nil)
	}
	l.mu.Lock()
	l.srv, l.setupURL = s, setupURL
	l.mu.Unlock()
	l.writeInstanceInfo()
	l.log.Info("arenile desktop ready", slog.String("url", l.base+"/admin/"), slog.Bool("first_run", !hasUsers))
	return nil
}

// panelURL is the page "Apri pannello" opens.
func (l *Launcher) panelURL() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.setupURL != "" {
		return l.setupURL
	}
	return l.base + "/admin/"
}

func (l *Launcher) writeInstanceInfo() {
	info := InstanceInfo{PID: os.Getpid(), BaseURL: l.base, OpenURL: l.panelURL()}
	if l.activate != nil {
		info.ActivateAddr, info.ActivateToken = l.activate.Addr(), l.activate.Token()
	}
	if err := WriteInstanceInfo(l.dataDir, info); err != nil {
		l.log.Warn("desktop instance file not written", slog.String("error", err.Error()))
	}
}

func (l *Launcher) setupCompleted() {
	l.mu.Lock()
	l.setupURL = ""
	l.mu.Unlock()
	l.writeInstanceInfo()
}

func (l *Launcher) current() *server {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.srv
}

// serveOnCurrent implements LANDeps.Serve on the running app instance.
func (l *Launcher) serveOnCurrent(ln net.Listener) func(context.Context) error {
	s := l.current()
	if s == nil {
		_ = ln.Close()
		return func(context.Context) error { return nil }
	}
	return s.app.ServeListener(ln)
}

// supervise restarts the server for restores and quits when it crashes.
func (l *Launcher) supervise(ctx context.Context) {
	for {
		s := l.current()
		select {
		case <-ctx.Done():
			return
		case req := <-l.rt.Restarts():
			if err := l.restart(ctx, req); err != nil {
				l.fail(err)
				return
			}
		case <-s.exited:
			if s.stopping.Load() {
				continue
			}
			err := s.err
			if err == nil {
				err = errors.New("desktop: the server stopped unexpectedly")
			}
			l.fail(err)
			return
		}
	}
}

func (l *Launcher) fail(err error) {
	l.log.Error("arenile desktop: fatal error", slog.String("error", err.Error()))
	l.mu.Lock()
	l.fatal = err
	l.mu.Unlock()
	l.ui.Notify("Arenile", T("notify.fatal"))
	l.ui.Quit()
}

// restart stops the server, restores the backup when the request names
// one, rebuilds the core configuration (desktop-config.json may have
// changed) and starts it again, LAN listener included. A failed restore
// keeps the current database (the server restarts on it); only a failed
// restart is fatal.
func (l *Launcher) restart(ctx context.Context, req Restart) error {
	name := req.Backup
	if name != "" {
		l.log.Info("arenile desktop: restoring", slog.String("name", name))
	} else {
		l.log.Info("arenile desktop: restarting with the new configuration")
	}
	settings, _ := l.rt.Settings(ctx)
	_ = l.rt.StopLAN(ctx)
	if s := l.current(); s != nil {
		if err := s.stop(); err != nil {
			l.log.Warn("desktop server stop", slog.String("error", err.Error()))
		}
	}
	var restoreErr error
	if name != "" {
		restoreErr = l.rt.RestoreNamed(context.WithoutCancel(ctx), name)
	}
	cfg, dropped, err := l.buildConfig()
	if err != nil {
		return err
	}
	l.cfg = cfg // read only by start, on this goroutine
	if err := l.start(context.WithoutCancel(ctx)); err != nil {
		return err
	}
	if settings.LANEnabled {
		if err := l.rt.StartLAN(ctx, settings.LANPort); err != nil {
			l.log.Warn("desktop LAN mode not restarted", slog.String("error", err.Error()))
		}
	}
	if dropped {
		l.notifyConfigurationIgnored()
	}
	switch {
	case name == "" && dropped:
		// Already notified: never report a dropped configuration as applied.
	case name == "":
		l.ui.Notify("Arenile", T("notify.configuration_applied"))
	case restoreErr != nil:
		l.log.Error("desktop restore failed", slog.String("error", restoreErr.Error()))
		l.ui.Notify("Arenile", T("notify.restore_fail"))
	default:
		l.ui.Notify("Arenile", T("notify.restore_ok"))
	}
	return nil
}

// shutdown stops the server and makes the on-exit backup (after the stop,
// so it contains every write).
func (l *Launcher) shutdown() {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	_ = l.rt.StopLAN(ctx)
	if s := l.current(); s != nil {
		if err := s.stop(); err != nil {
			l.log.Warn("desktop server stop", slog.String("error", err.Error()))
		}
	}
	if settings, _ := l.rt.Settings(ctx); settings.BackupOnExit {
		if _, err := l.rt.BackupNow(ctx, control.BackupExit); err != nil {
			l.log.Error("desktop exit backup failed", slog.String("error", err.Error()))
		}
	}
	RemoveInstanceInfo(l.dataDir)
	l.log.Info("arenile desktop stopped")
}

// menu builds the tray menu from the current settings (spec 29.1).
func (l *Launcher) menu() []MenuItem {
	s, _ := l.rt.Settings(context.Background())
	items := []MenuItem{
		{ID: MenuOpen, Label: T("menu.open"), OnClick: func() { _ = l.ui.OpenURL(l.panelURL()) }},
	}
	if b, ok := l.ui.(BrowserOpener); ok {
		items = append(items, MenuItem{ID: MenuBrowser, Label: T("menu.open_browser"), OnClick: func() { _ = b.OpenInBrowser(l.panelURL()) }})
	}
	items = append(items, []MenuItem{
		{ID: MenuBackup, Label: T("menu.backup"), OnClick: func() { go l.backupNow() }},
		{ID: MenuDataDir, Label: T("menu.data_dir"), OnClick: func() { _ = l.ui.OpenFolder(l.dataDir) }},
	}...)
	if l.rt.d.Autostart != nil {
		items = append(items, MenuItem{
			ID: MenuAutostart, Label: T("menu.autostart"), Checkbox: true, Checked: s.Autostart,
			OnClick: func() { go l.toggle(func(s *control.Settings) { s.Autostart = !s.Autostart }) },
		})
	}
	if l.rt.LANAvailable() {
		label := T("menu.lan")
		if d := l.rt.Runtime().Desktop; d != nil && d.LANURL != "" {
			label += " (" + d.LANURL + ")"
			if soon, at := l.certRenewalSoon(); soon {
				label += T("menu.lan_renewal", at)
			}
		}
		items = append(items, MenuItem{
			ID: MenuLAN, Label: label, Checkbox: true, Checked: s.LANEnabled,
			OnClick: func() { go l.toggle(func(s *control.Settings) { s.LANEnabled = !s.LANEnabled }) },
		}, MenuItem{
			// Always present (disabled while off): the tray keeps the item order.
			ID: MenuLANQR, Label: T("menu.lan_qr"), Disabled: !s.LANEnabled,
			OnClick: func() { _ = l.ui.OpenURL(l.base + PageLAN) },
		})
	}
	items = append(items,
		MenuItem{ID: MenuRestore, Label: T("menu.restore"), OnClick: func() { _ = l.ui.OpenURL(l.base + PageDesktop) }},
		MenuItem{ID: MenuRecover, Label: T("menu.reset_password"), OnClick: func() { go l.requestRecovery() }},
		MenuItem{ID: MenuUpdates, Label: T("menu.check_updates"), OnClick: func() { go l.checkUpdatesNow() }},
		MenuItem{ID: MenuAbout, Label: T("menu.about"), OnClick: func() { _ = l.ui.OpenURL(l.base + PageAbout) }},
		MenuItem{ID: MenuQuit, Label: T("menu.quit"), OnClick: l.ui.Quit},
	)
	return items
}

func (l *Launcher) refreshMenu() { l.ui.SetMenu(l.menu()) }

// CertRenewWarnBefore mirrors lan.RenewWarnBefore (the launcher does not
// import the adapter): how long before the LAN certificate regeneration
// the tray and a notification warn the operator.
const CertRenewWarnBefore = 60 * 24 * time.Hour

// certRenewalSoon reports whether the LAN certificate will be regenerated
// within CertRenewWarnBefore and the local date of that renewal.
func (l *Launcher) certRenewalSoon() (bool, string) {
	d := l.rt.Runtime().Desktop
	if d == nil || d.LANCertRenewsAt.IsZero() {
		return false, ""
	}
	if d.LANCertRenewsAt.Sub(l.o.Clock.Now()) > CertRenewWarnBefore {
		return false, ""
	}
	return true, d.LANCertRenewsAt.Local().Format("02/01/2006")
}

// warnCertRenewal notifies once per start when the LAN certificate is
// about to be regenerated: paired devices and browsers must then accept
// the new one, so the operator plans it (spec 29.1).
func (l *Launcher) warnCertRenewal() {
	if soon, at := l.certRenewalSoon(); soon {
		l.notifyPage(T("notify.cert_renewal", at), PageLAN)
	}
}

func (l *Launcher) backupNow() {
	b, err := l.rt.BackupNow(context.Background(), control.BackupManual)
	if err != nil {
		l.log.Error("desktop manual backup failed", slog.String("error", err.Error()))
		l.notifyPage(T("notify.backup_fail"), PageDesktop)
		return
	}
	l.notifyPage(T("notify.backup_ok", b.Name), PageDesktop)
}

func (l *Launcher) toggle(change func(*control.Settings)) {
	ctx := context.Background()
	s, _ := l.rt.Settings(ctx)
	change(&s)
	if _, err := l.rt.UpdateSettings(ctx, s); err != nil {
		l.log.Warn("desktop setting not changed", slog.String("error", err.Error()))
		l.ui.Notify("Arenile", T("notify.setting_fail", err.Error()))
		l.refreshMenu()
	}
}
