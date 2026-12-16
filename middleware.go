package debugbar

import (
	"bytes"
	"cmp"
	"encoding/json"
	"html"
	"mime"
	"net/http"
	"net/url"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"go.laravel.com/str"
	"go.laravel.com/view"
	"go.laravel.com/web"
)

// Watch is the global middleware that records each request, gives the
// request a collector that its queries, log lines, and other entries join,
// and adds the toolbar to HTML responses. The package prepends it to the
// global stack; remove it with m.Remove(debugbar.Watch{}) to stop recording.
type Watch struct {
	debugbar *Debugbar
}

// Handle records the request.
func (w Watch) Handle(r *web.Request, next web.Next) *web.Response {
	d := w.debugbar
	if d == nil || d.ignoresPath(r.URL.Path) || !d.allows(r) {
		return next(r)
	}

	started := time.Now()
	c := newCollector(d, str.UUID7(), started)
	payload := d.payload(r)
	res := next(r.WithContext(withCollector(r, c)))
	if res == nil {
		return res
	}
	snap := c.finish()
	d.describe(snap, r, res, started, payload)
	d.store.put(snap)

	if res.Header == nil {
		res.Header = http.Header{}
	}
	res.Header.Set("X-Debugbar-Id", snap.ID)
	if d.cfg.Inject {
		d.inject(r, res, snap.ID)
	}

	return res
}

// ignoresPath reports whether requests to path aren't recorded: the
// toolbar's own, and Config.IgnorePaths.
func (d *Debugbar) ignoresPath(path string) bool {
	if path == d.cfg.Path || strings.HasPrefix(path, d.cfg.Path+"/") || strings.HasPrefix(path, "/vendor/debugbar/") {
		return true
	}

	return matches(path, d.cfg.IgnorePaths)
}

// describe fills in what the request and its response were, once the
// handler has run.
func (d *Debugbar) describe(s *Snapshot, r *web.Request, res *web.Response, started time.Time, payload any) {
	status := cmp.Or(res.Status, http.StatusOK)
	uri := d.redactQuery(r.URL)
	s.Method = r.Method
	s.URI = uri
	s.URL = strings.TrimSuffix(r.Root(), "/") + uri
	s.Status = status
	s.DurationMS = msBetween(started, time.Now())
	s.InertiaRequest = r.Header.Get("X-Inertia") != ""
	s.InertiaPartial = r.Header.Get("X-Inertia-Partial-Data") != "" || r.Header.Get("X-Inertia-Partial-Except") != ""
	s.AJAX = s.InertiaRequest || r.IsAJAX() || r.Header.Get("Sec-Fetch-Mode") == "cors"
	s.Thresholds = Thresholds{
		SlowQueryMS:   d.cfg.SlowQueryMS,
		NPlusOne:      d.cfg.NPlusOneThreshold,
		SlowRequestMS: d.cfg.SlowRequestMS,
	}
	if d.editor != "" {
		s.Editor = &Editor{URL: d.editor, BasePath: d.basePath}
	}
	if d.cfg.Collectors.Memory {
		var stats runtime.MemStats
		runtime.ReadMemStats(&stats)
		s.Memory = &Memory{Peak: stats.HeapAlloc, Label: "Heap in use after the request"}
	}

	if route := r.Route(); route.URI != "" {
		s.Route = &Route{
			URI:        route.URI,
			Name:       route.Name,
			Handler:    route.Handler,
			Methods:    route.Methods,
			Domain:     route.Domain,
			Middleware: route.Middleware,
			Params:     routeParams(r, route.URI),
		}
	}

	var cookies []string
	for _, cookie := range r.Cookies() {
		cookies = append(cookies, cookie.Name)
	}
	sort.Strings(cookies)
	s.Request = RequestInfo{
		IP:      r.IP(),
		ID:      r.ID(),
		Headers: d.headers(r.Header),
		Query:   d.query(r.URL),
		Payload: payload,
		Cookies: cookies,
	}

	contentType := res.Header.Get("Content-Type")
	response := ResponseInfo{
		Status:      status,
		ContentType: contentType,
		Location:    res.Header.Get("Location"),
		Headers:     d.headers(res.Header),
	}
	if res.Body != nil {
		size := len(res.Body)
		response.Size = &size
	} else if length, err := strconv.Atoi(res.Header.Get("Content-Length")); err == nil {
		response.Size = &length
	}
	s.Response = response

	if d.cfg.Collectors.Session && r.HasSession() {
		s.Session = d.redactMap(r.Session().All())
	}
	if d.cfg.Collectors.Inertia {
		s.Inertia = d.inertiaPage(res, contentType)
	}
	s.Environment = d.environment()
}

// routeParams returns the values of the route's parameters.
var paramPattern = regexp.MustCompile(`\{([^}?:]+)[^}]*\}`)

func routeParams(r *web.Request, uri string) map[string]string {
	names := paramPattern.FindAllStringSubmatch(uri, -1)
	if len(names) == 0 {
		return nil
	}
	params := make(map[string]string, len(names))
	for _, name := range names {
		params[name[1]] = r.PathValue(name[1])
	}

	return params
}

// inertiaPage returns the Inertia page of a response: the JSON of an
// Inertia visit, or the page embedded in a first load's HTML.
func (d *Debugbar) inertiaPage(res *web.Response, contentType string) map[string]any {
	if len(res.Body) == 0 {
		return nil
	}
	var raw []byte
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch {
	case res.Header.Get("X-Inertia") != "" && mediaType == "application/json":
		raw = res.Body
	case mediaType == "text/html":
		start := bytes.Index(res.Body, []byte(`<script data-page=`))
		if start < 0 {
			return nil
		}
		open := bytes.IndexByte(res.Body[start:], '>')
		if open < 0 {
			return nil
		}
		body := res.Body[start+open+1:]
		end := bytes.Index(body, []byte(`</script>`))
		if end < 0 {
			return nil
		}
		raw = body[:end]
	default:
		return nil
	}
	var page map[string]any
	if err := json.Unmarshal(raw, &page); err != nil || page["component"] == nil {
		return nil
	}
	if props, ok := page["props"].(map[string]any); ok {
		page["props"] = d.redactMap(props)
	}

	return page
}

// inject adds the toolbar to an HTML page.
func (d *Debugbar) inject(r *web.Request, res *web.Response, id string) {
	if len(res.Body) == 0 || res.Status >= 300 && res.Status < 400 || r.Header.Get("X-Inertia") != "" {
		return
	}
	mediaType, _, _ := mime.ParseMediaType(res.Header.Get("Content-Type"))
	if mediaType != "text/html" {
		return
	}
	end := bytes.LastIndex(bytes.ToLower(res.Body), []byte("</body>"))
	if end < 0 {
		return
	}
	tag := `<script src="` + html.EscapeString(view.VendorAsset(r, "debugbar", "debugbar.js")) +
		`" data-debugbar-id="` + html.EscapeString(id) +
		`" data-debugbar-base="` + html.EscapeString(d.cfg.Path) +
		`" data-debugbar-css="` + html.EscapeString(view.VendorAsset(r, "debugbar", "debugbar.css")) +
		`" defer></script>` + "\n"
	body := make([]byte, 0, len(res.Body)+len(tag))
	body = append(body, res.Body[:end]...)
	body = append(body, tag...)
	body = append(body, res.Body[end:]...)
	res.Body = body
	res.Header.Del("Content-Length")
}

// headers returns h with the hidden headers' values replaced.
func (d *Debugbar) headers(h http.Header) map[string]string {
	out := make(map[string]string, len(h))
	for name, values := range h {
		lower := strings.ToLower(name)
		hide := false
		for _, hiddenName := range d.cfg.HiddenRequestHeaders {
			if strings.EqualFold(hiddenName, name) {
				hide = true
				break
			}
		}
		if hide {
			out[lower] = hidden
			continue
		}
		out[lower] = strings.Join(values, ", ")
	}

	return out
}

// query returns the query string's fields with hidden ones replaced.
func (d *Debugbar) query(u *url.URL) map[string]any {
	if u.RawQuery == "" {
		return nil
	}
	out := map[string]any{}
	for key, values := range u.Query() {
		switch {
		case d.hides(key):
			out[key] = hidden
		case len(values) == 1:
			out[key] = values[0]
		default:
			out[key] = values
		}
	}

	return out
}

// redactQuery returns u's path and query string with hidden fields' values
// replaced.
func (d *Debugbar) redactQuery(u *url.URL) string {
	if u.RawQuery == "" {
		return u.Path
	}
	query := u.Query()
	for key := range query {
		if d.hides(key) {
			query[key] = []string{hidden}
		}
	}

	return u.Path + "?" + query.Encode()
}

// payload returns the request's JSON or form body with hidden fields
// replaced, a note for a body the debugbar doesn't read, or nil for none.
func (d *Debugbar) payload(r *web.Request) any {
	if r.Body == nil || r.Body == http.NoBody || d.cfg.MaxPayloadBytes <= 0 {
		return nil
	}
	mediaType, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	switch {
	case mediaType == "application/json" || strings.HasSuffix(mediaType, "+json"):
	case mediaType == "application/x-www-form-urlencoded":
	case mediaType == "multipart/form-data":
		return "(multipart body not shown)"
	case mediaType == "":
		return nil
	default:
		return "(" + mediaType + " body not shown)"
	}

	body, err := r.PeekBody(d.cfg.MaxPayloadBytes + 1)
	if err != nil || len(body) == 0 {
		return nil
	}
	if len(body) > d.cfg.MaxPayloadBytes {
		return "(body over " + strconv.Itoa(d.cfg.MaxPayloadBytes) + " bytes not shown)"
	}
	if mediaType == "application/x-www-form-urlencoded" {
		form, err := url.ParseQuery(string(body))
		if err != nil {
			return "(malformed form body)"
		}
		out := map[string]any{}
		for key, values := range form {
			switch {
			case d.hides(key):
				out[key] = hidden
			case len(values) == 1:
				out[key] = values[0]
			default:
				out[key] = values
			}
		}
		return out
	}
	var decoded any
	if err := json.Unmarshal(body, &decoded); err != nil {
		return "(malformed JSON body)"
	}

	return d.redact(decoded)
}
