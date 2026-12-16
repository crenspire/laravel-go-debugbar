// Package debugbar adds a debug toolbar to the bottom of each page of a
// Laravel Go application, like Laravel Debugbar does for PHP applications. It
// shows what the request did: its log messages and dumps, a timeline, reported
// errors, database queries (with duplicates, slow queries, and likely N+1
// queries flagged), the request and response, the route, the session, the
// logged-in user, emails, cache operations, outgoing HTTP requests, dispatched
// events, and the Inertia page and its props.
//
// The toolbar follows the page's AJAX requests and Inertia visits too, and
// keeps the most recent requests in memory so you can go back to a redirect's
// earlier request.
//
// Install it by listing it in laravel.Options.Packages:
//
//	Packages: []laravel.Package{
//		debugbar.New(),
//	},
//
// The debugbar is on when DEBUGBAR_ENABLED is true, which it is by default
// only while APP_DEBUG is true and APP_ENV isn't production.
package debugbar

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"strings"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/web"
)

//go:embed public
var public embed.FS

// Version is the package's version, which the toolbar's Config tab shows.
const Version = "0.1.0"

// Collectors turns each kind of data on or off. Every collector is on unless
// its variable is set to false.
type Collectors struct {
	// Messages collects log lines and the package's dumps.
	// DEBUGBAR_COLLECT_MESSAGES.
	Messages bool
	// Queries collects database queries. DEBUGBAR_COLLECT_QUERIES.
	Queries bool
	// Exceptions collects reported errors. DEBUGBAR_COLLECT_EXCEPTIONS.
	Exceptions bool
	// Cache collects cache hits, misses, writes, and removals.
	// DEBUGBAR_COLLECT_CACHE.
	Cache bool
	// Mail collects emails, with a preview when MAIL_MAILER is log.
	// DEBUGBAR_COLLECT_MAIL.
	Mail bool
	// HTTPClient collects outgoing HTTP requests made with the framework's
	// client. DEBUGBAR_COLLECT_HTTP_CLIENT.
	HTTPClient bool
	// Events collects dispatched events and their fields.
	// DEBUGBAR_COLLECT_EVENTS.
	Events bool
	// Session collects the session's data. DEBUGBAR_COLLECT_SESSION.
	Session bool
	// Inertia collects the Inertia page and its props.
	// DEBUGBAR_COLLECT_INERTIA.
	Inertia bool
	// Memory collects the heap's size after the request.
	// DEBUGBAR_COLLECT_MEMORY.
	Memory bool
}

// Config is the package's settings.
type Config struct {
	// Enabled turns the debugbar on. DEBUGBAR_ENABLED sets it, and it is on
	// unless set only while APP_DEBUG is true and APP_ENV isn't production.
	// Never turn it on where strangers can reach the application: it shows
	// queries, the session, and the request's headers.
	Enabled bool
	// Inject adds the toolbar to HTML responses. Turn it off to keep
	// recording requests, and reading them from Path, without the toolbar.
	// DEBUGBAR_INJECT sets it, and it is on unless set.
	Inject bool
	// Path is where the toolbar reads recorded requests from.
	// DEBUGBAR_PATH sets it, and it is /_debugbar unless set. Requests under
	// it are never recorded.
	Path string
	// Capacity is how many requests are kept in memory; the oldest go first.
	// DEBUGBAR_CAPACITY sets it, and it is 100 unless set.
	Capacity int
	// SlowQueryMS marks queries that take at least this many milliseconds as
	// slow. DEBUGBAR_SLOW_QUERY_MS sets it, and it is 100 unless set.
	SlowQueryMS int
	// NPlusOneThreshold flags a select that runs at least this many times in
	// one request as a likely N+1 query. DEBUGBAR_N_PLUS_ONE_THRESHOLD sets
	// it, and it is 5 unless set. 0 turns the hint off.
	NPlusOneThreshold int
	// SlowRequestMS colors the request's duration red from this many
	// milliseconds. DEBUGBAR_SLOW_REQUEST_MS sets it, and it is 1000 unless
	// set.
	SlowRequestMS int
	// Editor makes file locations links that open in your editor: vscode,
	// cursor, windsurf, zed, sublime, phpstorm, idea, goland, or a URL with
	// {file} and {line} in it. DEBUGBAR_EDITOR sets it, and it is vscode
	// unless set. Set it to none to show plain locations.
	Editor string
	// EditorBasePath is the directory that relative locations start from, as
	// your editor sees it. Set it when the application runs in a container
	// whose paths differ from your machine's. DEBUGBAR_EDITOR_BASE_PATH sets
	// it, and it is the application's base path unless set.
	EditorBasePath string
	// Collectors turns each kind of data on or off.
	Collectors Collectors
	// IgnorePaths are request paths that aren't recorded, besides Path. A
	// path ending in * matches every path it starts. DEBUGBAR_IGNORE_PATHS
	// sets them, separated by commas, and they are /up, /favicon.ico,
	// /build/*, /vendor/*, and /storage/* unless set.
	IgnorePaths []string
	// HiddenRequestHeaders are headers whose values are replaced by
	// ******** , matched without regard to case. Set them in code.
	HiddenRequestHeaders []string
	// HiddenRequestParameters are payload, query string, session, and user
	// fields whose values are replaced by ********. Any field whose name
	// contains password, token, or secret is hidden too. Set them in code.
	HiddenRequestParameters []string
	// MaxPayloadBytes is how much of a request's body is read to show its
	// payload. Set it in code; it is 64 KiB unless set.
	MaxPayloadBytes int
	// MaxEntries caps how many of each kind of entry one request keeps, so a
	// loop can't fill memory. Set it in code; it is 500 unless set.
	MaxEntries int
	// Gate decides which requests get the toolbar and may read recorded
	// requests. Set it in code, such as to allow only local addresses.
	// Unless set, every request may while the debugbar is enabled.
	Gate func(r *web.Request) bool
}

// Debugbar is the package. Install it with laravel.Options.Packages.
type Debugbar struct {
	configure []func(cfg *Config)
	cfg       Config
	app       *config.Config
	store     *store
	editor    string
	basePath  string
	runtime   map[string]any
}

// New returns the package. Each configure function changes the settings that
// the package read from the environment:
//
//	debugbar.New(func(cfg *debugbar.Config) {
//		cfg.Editor = "cursor"
//	})
func New(configure ...func(cfg *Config)) *Debugbar {
	return &Debugbar{configure: configure}
}

// Register installs the package in an application.
func (d *Debugbar) Register(app *laravel.Registrar) error {
	env := app.Env()
	appCfg := app.Config()
	cfg := Config{
		Enabled:           env.Bool("DEBUGBAR_ENABLED", appCfg.App.Debug && appCfg.App.Env != config.Production),
		Inject:            env.Bool("DEBUGBAR_INJECT", true),
		Path:              env.String("DEBUGBAR_PATH", "/_debugbar"),
		Capacity:          env.Int("DEBUGBAR_CAPACITY", 100),
		SlowQueryMS:       env.Int("DEBUGBAR_SLOW_QUERY_MS", 100),
		NPlusOneThreshold: env.Int("DEBUGBAR_N_PLUS_ONE_THRESHOLD", 5),
		SlowRequestMS:     env.Int("DEBUGBAR_SLOW_REQUEST_MS", 1000),
		Editor:            env.String("DEBUGBAR_EDITOR", "vscode"),
		EditorBasePath:    env.String("DEBUGBAR_EDITOR_BASE_PATH", ""),
		Collectors: Collectors{
			Messages:   env.Bool("DEBUGBAR_COLLECT_MESSAGES", true),
			Queries:    env.Bool("DEBUGBAR_COLLECT_QUERIES", true),
			Exceptions: env.Bool("DEBUGBAR_COLLECT_EXCEPTIONS", true),
			Cache:      env.Bool("DEBUGBAR_COLLECT_CACHE", true),
			Mail:       env.Bool("DEBUGBAR_COLLECT_MAIL", true),
			HTTPClient: env.Bool("DEBUGBAR_COLLECT_HTTP_CLIENT", true),
			Events:     env.Bool("DEBUGBAR_COLLECT_EVENTS", true),
			Session:    env.Bool("DEBUGBAR_COLLECT_SESSION", true),
			Inertia:    env.Bool("DEBUGBAR_COLLECT_INERTIA", true),
			Memory:     env.Bool("DEBUGBAR_COLLECT_MEMORY", true),
		},
		IgnorePaths: env.List("DEBUGBAR_IGNORE_PATHS"),
		HiddenRequestHeaders: []string{
			"authorization", "proxy-authorization", "cookie", "set-cookie",
			"x-csrf-token", "x-xsrf-token", "x-api-key",
		},
		HiddenRequestParameters: []string{
			"password", "password_confirmation", "current_password", "_token",
			"token", "api_key", "secret", "card_number", "cvc", "cvv",
			"remember_token", "two_factor_secret", "two_factor_recovery_codes",
		},
		MaxPayloadBytes: 64 << 10,
		MaxEntries:      500,
	}
	if len(cfg.IgnorePaths) == 0 {
		cfg.IgnorePaths = []string{"/up", "/favicon.ico", "/build/*", "/vendor/*", "/storage/*"}
	}
	for _, change := range d.configure {
		change(&cfg)
	}
	cfg.Path = "/" + strings.Trim(cfg.Path, "/")
	if err := cfg.check(); err != nil {
		return err
	}
	d.cfg = cfg
	d.app = appCfg
	d.store = newStore(cfg.Capacity)
	d.editor = editorURL(cfg.Editor)
	d.basePath = cfg.EditorBasePath
	if d.basePath == "" {
		d.basePath = appCfg.App.BasePath
	}
	if d.basePath == "" {
		d.basePath, _ = os.Getwd()
	}
	d.runtime = runtimeInfo()

	app.Services(d)
	if !cfg.Enabled {
		return nil
	}

	assets, err := fs.Sub(public, "public")
	if err != nil {
		return err
	}
	app.Assets("debugbar", assets)
	app.Bare(d.routes)
	app.Middleware(func(m *laravel.Middleware) {
		m.Global.Prepend(Watch{debugbar: d})
	})
	app.LogHandler(d.wrapLogHandler)
	if cfg.Collectors.Events {
		app.Listeners(laravel.Listen(d.eventDispatched))
	}

	return nil
}

// check returns a descriptive error for each setting that can't work.
func (cfg Config) check() error {
	var errs []error
	if cfg.Path == "/" {
		errs = append(errs, errors.New("debugbar: the toolbar's data can't be served at /: set DEBUGBAR_PATH to a path such as /_debugbar"))
	}
	if cfg.Capacity < 1 {
		errs = append(errs, fmt.Errorf("debugbar: can't keep %d requests: set DEBUGBAR_CAPACITY to 1 or more", cfg.Capacity))
	}
	if cfg.SlowQueryMS < 0 {
		errs = append(errs, fmt.Errorf("debugbar: a query can't be slow after %d milliseconds: set DEBUGBAR_SLOW_QUERY_MS to 0 or more", cfg.SlowQueryMS))
	}
	if cfg.NPlusOneThreshold < 0 || cfg.NPlusOneThreshold == 1 {
		errs = append(errs, fmt.Errorf("debugbar: the N+1 threshold %d would flag every query: set DEBUGBAR_N_PLUS_ONE_THRESHOLD to 2 or more, or 0 to turn the hint off", cfg.NPlusOneThreshold))
	}
	if cfg.MaxEntries < 1 {
		errs = append(errs, errors.New("debugbar: Config.MaxEntries must be 1 or more"))
	}
	if cfg.Editor != "" && cfg.Editor != "none" && editorURL(cfg.Editor) == "" {
		errs = append(errs, fmt.Errorf("debugbar: %q isn't an editor the debugbar knows: set DEBUGBAR_EDITOR to vscode, cursor, windsurf, zed, sublime, phpstorm, idea, goland, none, or a URL with {file} and {line}", cfg.Editor))
	}

	return errors.Join(errs...)
}

// Config returns the settings the package registered with.
func (d *Debugbar) Config() Config {
	return d.cfg
}

// From returns the Debugbar that ctx's application installed. It panics if
// the application didn't list the package in laravel.Options.Packages.
func From(ctx context.Context) *Debugbar {
	return laravel.ServicesOf[*Debugbar](ctx)
}

// Requests returns the summaries of the recorded requests, newest first.
func (d *Debugbar) Requests() []Summary {
	return d.store.list()
}

// Request returns a recorded request's data, as the toolbar reads it, and
// whether it is still kept.
func (d *Debugbar) Request(id string) (*Snapshot, bool) {
	return d.store.get(id)
}

// allows reports whether r may see the toolbar and the recorded requests.
func (d *Debugbar) allows(r *web.Request) bool {
	return d.cfg.Gate == nil || d.cfg.Gate(r)
}

// matches reports whether name is one of patterns, where a pattern ending in
// * matches every name it starts.
func matches(name string, patterns []string) bool {
	for _, pattern := range patterns {
		if prefix, ok := strings.CutSuffix(pattern, "*"); ok {
			if strings.HasPrefix(name, prefix) {
				return true
			}
		} else if name == pattern {
			return true
		}
	}

	return false
}

// editorURL returns the URL template of a named editor, the template itself
// when it has {file} in it, or "" for none.
func editorURL(editor string) string {
	switch strings.ToLower(strings.TrimSpace(editor)) {
	case "", "none":
		return ""
	case "vscode":
		return "vscode://file/{file}:{line}"
	case "vscode-insiders":
		return "vscode-insiders://file/{file}:{line}"
	case "cursor":
		return "cursor://file/{file}:{line}"
	case "windsurf":
		return "windsurf://file/{file}:{line}"
	case "zed":
		return "zed://file/{file}:{line}"
	case "sublime":
		return "subl://open?url=file://{file}&line={line}"
	case "phpstorm":
		return "phpstorm://open?file={file}&line={line}"
	case "idea":
		return "idea://open?file={file}&line={line}"
	case "goland":
		return "goland://open?file={file}&line={line}"
	}
	if strings.Contains(editor, "{file}") {
		return editor
	}

	return ""
}
