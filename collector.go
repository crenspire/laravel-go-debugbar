package debugbar

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"
)

// collector gathers what one request does into its snapshot.
type collector struct {
	debugbar *Debugbar
	started  time.Time

	mu       sync.Mutex
	closed   bool
	snap     *Snapshot
	mails    map[string]int
	measures map[string]time.Time
}

type collectorKey struct{}

func newCollector(d *Debugbar, id string, started time.Time) *collector {
	snap := &Snapshot{
		ID:         id,
		Version:    1,
		At:         started.UTC(),
		Messages:   []Message{},
		Exceptions: []Exception{},
		Queries:    []Query{},
		Cache:      []CacheOp{},
		HTTP:       []HTTPRequest{},
		Mail:       []Mail{},
		Measures:   []Span{},
	}
	collectors := d.cfg.Collectors
	if collectors.Events {
		snap.Events = []Event{}
	}
	if !collectors.Messages {
		snap.Messages = nil
	}
	if !collectors.Exceptions {
		snap.Exceptions = nil
	}
	if !collectors.Queries {
		snap.Queries = nil
	}
	if !collectors.Cache {
		snap.Cache = nil
	}
	if !collectors.HTTPClient {
		snap.HTTP = nil
	}
	if !collectors.Mail {
		snap.Mail = nil
	}

	return &collector{
		debugbar: d,
		started:  started,
		snap:     snap,
		mails:    map[string]int{},
		measures: map[string]time.Time{},
	}
}

func withCollector(ctx context.Context, c *collector) context.Context {
	return context.WithValue(ctx, collectorKey{}, c)
}

// collectorOf returns the collector of the request ctx belongs to, or nil.
func collectorOf(ctx context.Context) *collector {
	if ctx == nil {
		return nil
	}
	c, _ := ctx.Value(collectorKey{}).(*collector)

	return c
}

// ms returns the milliseconds from the request's start to t.
func (c *collector) ms(t time.Time) float64 {
	return round(float64(t.Sub(c.started).Microseconds()) / 1000)
}

// update runs change on the snapshot unless the request has finished.
func (c *collector) update(change func(s *Snapshot)) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if !c.closed {
		change(c.snap)
	}
}

// full reports whether a collection already has the most entries a request
// keeps, and counts the entry as dropped when it has.
func (c *collector) full(s *Snapshot, length int) bool {
	if length < c.debugbar.cfg.MaxEntries {
		return false
	}
	s.Dropped++

	return true
}

// finish closes the collector and returns its snapshot, which no longer
// changes.
func (c *collector) finish() *Snapshot {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.closed = true
	now := time.Now()
	for label, started := range c.measures {
		c.snap.Measures = append(c.snap.Measures, Span{Label: label, StartMS: c.ms(started), DurationMS: msBetween(started, now)})
	}

	return c.snap
}

func (c *collector) message(m Message) {
	if c == nil || !c.debugbar.cfg.Collectors.Messages {
		return
	}
	c.update(func(s *Snapshot) {
		if !c.full(s, len(s.Messages)) {
			s.Messages = append(s.Messages, m)
		}
	})
}

// Debug adds a debug message to the request's Messages tab. Its args are
// key-value pairs, like slog's, which the toolbar shows as the message's
// context. Debug does nothing outside a recorded request, so calls may stay
// in code that also runs in production.
func Debug(ctx context.Context, message string, args ...any) {
	add(ctx, "debug", message, args)
}

// Info adds an info message to the request's Messages tab. See [Debug].
func Info(ctx context.Context, message string, args ...any) {
	add(ctx, "info", message, args)
}

// Notice adds a notice to the request's Messages tab. See [Debug].
func Notice(ctx context.Context, message string, args ...any) {
	add(ctx, "notice", message, args)
}

// Warning adds a warning to the request's Messages tab. See [Debug].
func Warning(ctx context.Context, message string, args ...any) {
	add(ctx, "warning", message, args)
}

// Error adds an error message to the request's Messages tab. It doesn't
// report an error; see [Debug].
func Error(ctx context.Context, message string, args ...any) {
	add(ctx, "error", message, args)
}

func add(ctx context.Context, level, message string, args []any) {
	c := collectorOf(ctx)
	if c == nil {
		return
	}
	c.message(Message{
		Level:    level,
		Message:  message,
		Context:  c.debugbar.redactMap(pairs(args)),
		Location: caller(3),
		AtMS:     c.ms(time.Now()),
	})
}

// Dump shows value in the request's Messages tab, as a tree you can expand,
// with where Dump was called. The label names it; it is the value's type
// unless given:
//
//	debugbar.Dump(r, filters, "filters")
//
// Dump does nothing outside a recorded request.
func Dump(ctx context.Context, value any, label ...string) {
	c := collectorOf(ctx)
	if c == nil {
		return
	}
	name := fmt.Sprintf("%T", value)
	if len(label) > 0 && label[0] != "" {
		name = label[0]
	}
	c.message(Message{
		Level:    "dump",
		Message:  name,
		Value:    plainValue(value),
		Location: caller(2),
		AtMS:     c.ms(time.Now()),
	})
}

// StartMeasure starts timing a span of the request, which the Timeline tab
// shows once [StopMeasure] stops it, or the request ends.
func StartMeasure(ctx context.Context, label string) {
	c := collectorOf(ctx)
	if c == nil {
		return
	}
	now := time.Now()
	c.update(func(*Snapshot) {
		c.measures[label] = now
	})
}

// StopMeasure stops timing the span that [StartMeasure] started with label.
func StopMeasure(ctx context.Context, label string) {
	c := collectorOf(ctx)
	if c == nil {
		return
	}
	now := time.Now()
	c.update(func(s *Snapshot) {
		started, ok := c.measures[label]
		if !ok {
			return
		}
		delete(c.measures, label)
		if !c.full(s, len(s.Measures)) {
			s.Measures = append(s.Measures, Span{Label: label, StartMS: c.ms(started), DurationMS: msBetween(started, now)})
		}
	})
}

// Measure times work as a span of the request's timeline, and returns its
// error:
//
//	err := debugbar.Measure(r, "Build the report", func() error {
//		return report.Build(r)
//	})
func Measure(ctx context.Context, label string, work func() error) error {
	StartMeasure(ctx, label)
	defer StopMeasure(ctx, label)

	return work()
}

// pairs turns slog-style arguments, key-value pairs and slog.Attr values,
// into a map.
func pairs(args []any) map[string]any {
	if len(args) == 0 {
		return nil
	}
	out := make(map[string]any, len(args)/2)
	for i := 0; i < len(args); i++ {
		switch arg := args[i].(type) {
		case slog.Attr:
			out[arg.Key] = plainValue(arg.Value.Resolve().Any())
		case string:
			if i+1 < len(args) {
				out[arg] = plainValue(args[i+1])
				i++
			} else {
				out["!BADKEY"] = arg
			}
		default:
			out["!BADKEY"] = plainValue(arg)
		}
	}

	return out
}

// plainValue returns v as JSON would decode it, so the toolbar can show it
// as a tree, or as text when it can't be encoded.
func plainValue(v any) any {
	switch v := v.(type) {
	case nil, string, bool, int, int64, float64:
		return v
	case error:
		return v.Error()
	}
	encoded, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprintf("%+v", v)
	}
	var decoded any
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		return string(encoded)
	}

	return decoded
}

// caller returns the file and line skip frames up, such as where Dump was
// called.
func caller(skip int) string {
	_, file, line, ok := runtime.Caller(skip)
	if !ok {
		return ""
	}

	return file + ":" + strconv.Itoa(line)
}

func msBetween(from, to time.Time) float64 {
	return round(float64(to.Sub(from).Microseconds()) / 1000)
}

// round keeps two decimals, enough for milliseconds.
func round(ms float64) float64 {
	return float64(int64(ms*100+0.5)) / 100
}

// hidden replaces the values the debugbar doesn't show.
const hidden = "********"

// hides reports whether the field named key is hidden.
func (d *Debugbar) hides(key string) bool {
	lower := strings.ToLower(key)
	if strings.Contains(lower, "password") || strings.Contains(lower, "token") || strings.Contains(lower, "secret") {
		return true
	}
	for _, name := range d.cfg.HiddenRequestParameters {
		if strings.EqualFold(name, key) {
			return true
		}
	}

	return false
}

// redact returns v with the values of hidden fields replaced, at any depth.
func (d *Debugbar) redact(v any) any {
	switch v := v.(type) {
	case map[string]any:
		return d.redactMap(v)
	case []any:
		out := make([]any, len(v))
		for i, item := range v {
			out[i] = d.redact(item)
		}
		return out
	}

	return v
}

// redactMap returns a copy of m with the values of hidden fields replaced.
func (d *Debugbar) redactMap(m map[string]any) map[string]any {
	if m == nil {
		return nil
	}
	out := make(map[string]any, len(m))
	for key, value := range m {
		if d.hides(key) && value != nil && value != "" {
			out[key] = hidden
		} else {
			out[key] = d.redact(value)
		}
	}

	return out
}
