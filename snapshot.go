package debugbar

import (
	"fmt"
	"os"
	"runtime"
	"runtime/debug"
	"strings"
	"time"
)

// Snapshot is everything the debugbar recorded about one request, as the
// toolbar reads it from Config.Path. Every collection is a slice, which is
// empty when the request had none of that kind, or nil when its collector is
// off.
type Snapshot struct {
	ID             string         `json:"id"`
	Version        int            `json:"version"`
	At             time.Time      `json:"at"`
	Method         string         `json:"method"`
	URI            string         `json:"uri"`
	URL            string         `json:"url"`
	Status         int            `json:"status"`
	DurationMS     float64        `json:"duration_ms"`
	AJAX           bool           `json:"ajax"`
	InertiaRequest bool           `json:"inertia_request"`
	InertiaPartial bool           `json:"inertia_partial,omitempty"`
	Thresholds     Thresholds     `json:"thresholds"`
	Memory         *Memory        `json:"memory,omitempty"`
	Editor         *Editor        `json:"editor,omitempty"`
	Route          *Route         `json:"route,omitempty"`
	Request        RequestInfo    `json:"request"`
	Response       ResponseInfo   `json:"response"`
	Session        map[string]any `json:"session,omitempty"`
	// Auth is the logged-in user, which RecordUser records, or null for a
	// guest or a request that RecordUser didn't run on.
	Auth        *Auth          `json:"auth"`
	Messages    []Message      `json:"messages"`
	Exceptions  []Exception    `json:"exceptions"`
	Queries     []Query        `json:"queries"`
	QueriesDrop int            `json:"queries_dropped,omitempty"`
	Cache       []CacheOp      `json:"cache"`
	HTTP        []HTTPRequest  `json:"http"`
	Mail        []Mail         `json:"mail"`
	Events      []Event        `json:"events"`
	Measures    []Span         `json:"measures"`
	Inertia     map[string]any `json:"inertia,omitempty"`
	Environment Environment    `json:"environment"`
	Dropped     int            `json:"dropped,omitempty"`
}

// Summary is a recorded request as the toolbar lists it.
type Summary struct {
	ID         string    `json:"id"`
	At         time.Time `json:"at"`
	Method     string    `json:"method"`
	URI        string    `json:"uri"`
	Status     int       `json:"status"`
	DurationMS float64   `json:"duration_ms"`
	AJAX       bool      `json:"ajax"`
	Inertia    bool      `json:"inertia"`
	Exceptions int       `json:"exceptions"`
}

// Thresholds are the limits the toolbar warns about.
type Thresholds struct {
	SlowQueryMS   int `json:"slow_query_ms"`
	NPlusOne      int `json:"n_plus_one"`
	SlowRequestMS int `json:"slow_request_ms"`
}

// Memory is the heap's size after the request.
type Memory struct {
	Peak  uint64 `json:"peak"`
	Label string `json:"label"`
}

// Editor is how the toolbar links file locations to your editor.
type Editor struct {
	URL      string `json:"url"`
	BasePath string `json:"base_path"`
}

// Route is the route that handled the request.
type Route struct {
	URI        string            `json:"uri"`
	Name       string            `json:"name,omitempty"`
	Handler    string            `json:"handler,omitempty"`
	Methods    []string          `json:"methods,omitempty"`
	Domain     string            `json:"domain,omitempty"`
	Middleware []string          `json:"middleware,omitempty"`
	Params     map[string]string `json:"params,omitempty"`
}

// RequestInfo is the incoming request.
type RequestInfo struct {
	IP      string            `json:"ip"`
	ID      string            `json:"id,omitempty"`
	Headers map[string]string `json:"headers"`
	Query   map[string]any    `json:"query,omitempty"`
	Payload any               `json:"payload,omitempty"`
	Cookies []string          `json:"cookies,omitempty"`
}

// ResponseInfo is the response the request got.
type ResponseInfo struct {
	Status      int               `json:"status"`
	ContentType string            `json:"content_type,omitempty"`
	Size        *int              `json:"size,omitempty"`
	Location    string            `json:"location,omitempty"`
	Headers     map[string]string `json:"headers"`
}

// Auth is the logged-in user.
type Auth struct {
	ID   string         `json:"id"`
	Type string         `json:"type,omitempty"`
	User map[string]any `json:"user,omitempty"`
}

// Message is a log line or a dump. At and the other times are milliseconds
// since the request started.
type Message struct {
	Level    string         `json:"level"`
	Message  string         `json:"message"`
	Context  map[string]any `json:"context,omitempty"`
	Value    any            `json:"value,omitempty"`
	Label    string         `json:"label,omitempty"`
	Location string         `json:"location,omitempty"`
	AtMS     float64        `json:"at_ms"`
}

// Exception is a reported error.
type Exception struct {
	Class    string  `json:"class"`
	Message  string  `json:"message"`
	Location string  `json:"location,omitempty"`
	Stack    any     `json:"stack,omitempty"`
	AtMS     float64 `json:"at_ms"`
}

// Query is a database query. AtMS is when it started.
type Query struct {
	SQL        string  `json:"sql"`
	DurationMS float64 `json:"duration_ms"`
	Connection string  `json:"connection,omitempty"`
	Slow       bool    `json:"slow,omitempty"`
	AtMS       float64 `json:"at_ms"`
}

// CacheOp is a cache hit, miss, write, or removal.
type CacheOp struct {
	Op    string  `json:"op"`
	Key   any     `json:"key"`
	Store any     `json:"store,omitempty"`
	AtMS  float64 `json:"at_ms"`
}

// HTTPRequest is an outgoing HTTP request. AtMS is when it started.
type HTTPRequest struct {
	Method     string  `json:"method"`
	URL        string  `json:"url"`
	Status     any     `json:"status,omitempty"`
	Error      any     `json:"error,omitempty"`
	DurationMS float64 `json:"duration_ms"`
	AtMS       float64 `json:"at_ms"`
}

// Mail is an email. Its addresses, subject, and bodies are known when the
// application sends mail with the log mailer.
type Mail struct {
	ID       string  `json:"id,omitempty"`
	Mailer   string  `json:"mailer,omitempty"`
	Mailable string  `json:"mailable,omitempty"`
	From     string  `json:"from,omitempty"`
	To       string  `json:"to,omitempty"`
	CC       string  `json:"cc,omitempty"`
	BCC      string  `json:"bcc,omitempty"`
	Subject  string  `json:"subject,omitempty"`
	Text     string  `json:"text,omitempty"`
	HTML     string  `json:"html,omitempty"`
	AtMS     float64 `json:"at_ms"`
}

// Event is a dispatched event.
type Event struct {
	Name    string  `json:"name"`
	Payload any     `json:"payload,omitempty"`
	AtMS    float64 `json:"at_ms"`
}

// Span is a span of time that the application measured with Measure or
// StartMeasure.
type Span struct {
	Label      string  `json:"label"`
	StartMS    float64 `json:"start_ms"`
	DurationMS float64 `json:"duration_ms"`
}

// Environment describes the application and the process.
type Environment struct {
	App      map[string]any `json:"app"`
	Runtime  map[string]any `json:"runtime"`
	Debugbar map[string]any `json:"debugbar,omitempty"`
}

// summary returns s as the toolbar lists it.
func (s *Snapshot) summary() Summary {
	return Summary{
		ID:         s.ID,
		At:         s.At,
		Method:     s.Method,
		URI:        s.URI,
		Status:     s.Status,
		DurationMS: s.DurationMS,
		AJAX:       s.AJAX,
		Inertia:    s.InertiaRequest,
		Exceptions: len(s.Exceptions),
	}
}

// runtimeInfo describes the process, once at startup.
func runtimeInfo() map[string]any {
	info := map[string]any{
		"Go":        strings.TrimPrefix(runtime.Version(), "go"),
		"Framework": "Laravel Go",
		"OS":        runtime.GOOS + "/" + runtime.GOARCH,
		"PID":       os.Getpid(),
		"CPUs":      runtime.NumCPU(),
	}
	if build, ok := debug.ReadBuildInfo(); ok {
		for _, dep := range build.Deps {
			if dep.Path == "go.laravel.com" {
				info["Framework"] = "Laravel Go " + dep.Version
			}
		}
		if build.Main.Path != "" {
			info["Module"] = build.Main.Path
		}
	}
	if host, err := os.Hostname(); err == nil {
		info["Host"] = host
	}

	return info
}

// environment describes the application and the process for one request.
func (d *Debugbar) environment() Environment {
	app := d.app.App
	runtimeInfo := make(map[string]any, len(d.runtime)+1)
	for key, value := range d.runtime {
		runtimeInfo[key] = value
	}
	runtimeInfo["Goroutines"] = runtime.NumGoroutine()

	return Environment{
		App: map[string]any{
			"Name":        app.Name,
			"Environment": string(app.Env),
			"Debug":       app.Debug,
			"URL":         app.URL,
			"Base path":   app.BasePath,
			"Cloud":       app.Cloud,
		},
		Runtime: runtimeInfo,
		Debugbar: map[string]any{
			"Version":         Version,
			"Stored requests": fmt.Sprintf("%d of %d", d.store.len(), d.cfg.Capacity),
			"Path":            d.cfg.Path,
		},
	}
}
