package debugbar

import (
	"context"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
)

// wrapLogHandler is the package's log handler: it passes each record on to
// the application's handler, and turns the records of recorded requests into
// the toolbar's entries.
func (d *Debugbar) wrapLogHandler(next slog.Handler) slog.Handler {
	// A handler that already observes for d, such as an Options.Logger built
	// with LogHandler, isn't wrapped twice.
	if h, ok := next.(*logHandler); ok && h.debugbar == d {
		return next
	}

	return &logHandler{debugbar: d, next: next}
}

// LogHandler wraps next so that the debugbar sees its records, for a logger
// that Laravel doesn't wrap with package log handlers, such as
// laravel.Options.Logger in tests:
//
//	bar := debugbar.New()
//	laraveltest.New(t, laravel.Options{
//		Packages: []laravel.Package{bar},
//		Logger:   slog.New(bar.LogHandler(slog.NewTextHandler(t.Output(), nil))),
//	})
func (d *Debugbar) LogHandler(next slog.Handler) slog.Handler {
	return d.wrapLogHandler(next)
}

// logHandler sends each record to the application's handler, when it wants
// the record, and to the request's collector.
type logHandler struct {
	debugbar *Debugbar
	next     slog.Handler
	attrs    []slog.Attr
	groups   []string
}

// Enabled lets records through that the application's handler wants, or
// that a recorded request logs: Laravel logs queries, cache operations,
// emails, and outgoing requests at the debug level, so the debugbar asks for
// debug records even when LOG_LEVEL is higher.
func (h *logHandler) Enabled(ctx context.Context, level slog.Level) bool {
	return h.next.Enabled(ctx, level) || collectorOf(ctx) != nil
}

// Handle passes the record on, and records it.
func (h *logHandler) Handle(ctx context.Context, record slog.Record) error {
	var err error
	if h.next.Enabled(ctx, record.Level) {
		err = h.next.Handle(ctx, record)
	}
	if c := collectorOf(ctx); c != nil {
		fields := map[string]any{}
		for _, attr := range h.attrs {
			put(fields, attr)
		}
		var own []slog.Attr
		record.Attrs(func(attr slog.Attr) bool {
			own = append(own, attr)
			return true
		})
		for _, attr := range grouped(h.groups, own) {
			put(fields, attr)
		}
		at := record.Time
		if at.IsZero() {
			at = time.Now()
		}
		c.observe(at, record.Level, record.Message, fields)
	}

	return err
}

// WithAttrs returns a handler whose records carry attrs.
func (h *logHandler) WithAttrs(attrs []slog.Attr) slog.Handler {
	clone := *h
	clone.next = h.next.WithAttrs(attrs)
	clone.attrs = append(slices.Clip(h.attrs), grouped(h.groups, attrs)...)

	return &clone
}

// WithGroup returns a handler whose records' attributes are in the group.
func (h *logHandler) WithGroup(name string) slog.Handler {
	clone := *h
	clone.next = h.next.WithGroup(name)
	if name != "" {
		clone.groups = append(slices.Clip(h.groups), name)
	}

	return &clone
}

// The attributes that tag a record with its work, which messages leave out
// of their context.
var workAttrs = []string{"request_id", "trace_id", "span_id", "command", "job", "job_id", "task", "tick", "workflow", "workflow_run", "step", "attempt", "cloud_request_id"}

// observe turns a log record into the entry it stands for.
func (c *collector) observe(at time.Time, level slog.Level, message string, fields map[string]any) {
	collectors := c.debugbar.cfg.Collectors
	switch {
	case message == "query" && has(fields, "sql"):
		if collectors.Queries {
			c.query(at, fields)
		}
	case strings.HasPrefix(message, "cache ") && has(fields, "store"):
		if collectors.Cache {
			op := strings.TrimPrefix(message, "cache ")
			c.update(func(s *Snapshot) {
				if !c.full(s, len(s.Cache)) {
					s.Cache = append(s.Cache, CacheOp{Op: op, Key: fields["key"], Store: fields["store"], AtMS: c.ms(at)})
				}
			})
		}
	case message == "mail sent" && has(fields, "mailer"):
		if collectors.Mail {
			c.mail(at, fields, func(m *Mail) {
				m.Mailer = text(fields["mailer"])
				m.Mailable = text(fields["mailable"])
			})
		}
	case message == "mail logged" && has(fields, "subject"):
		if collectors.Mail {
			c.mail(at, fields, func(m *Mail) {
				m.From = text(fields["from"])
				m.To = text(fields["to"])
				m.CC = text(fields["cc"])
				m.BCC = text(fields["bcc"])
				m.Subject = text(fields["subject"])
				m.Text = text(fields["text"])
				if m.Mailer == "" {
					m.Mailer = "log"
				}
			})
		}
	case message == "mail logged html" && has(fields, "html"):
		if collectors.Mail {
			c.mail(at, fields, func(m *Mail) {
				m.HTML = text(fields["html"])
			})
		}
	case isClientRequest(message, fields):
		if collectors.HTTPClient {
			c.clientRequest(at, message, fields)
		}
	case level >= slog.LevelError && has(fields, "type") && (has(fields, "location") || has(fields, "stack") || has(fields, "method")):
		if collectors.Exceptions {
			c.update(func(s *Snapshot) {
				if !c.full(s, len(s.Exceptions)) {
					s.Exceptions = append(s.Exceptions, Exception{
						Class:    text(fields["type"]),
						Message:  message,
						Location: text(fields["location"]),
						Stack:    fields["stack"],
						AtMS:     c.ms(at),
					})
				}
			})
		}
	default:
		if !collectors.Messages {
			return
		}
		extra := map[string]any{}
		for key, value := range fields {
			if !slices.Contains(workAttrs, key) {
				extra[key] = value
			}
		}
		c.message(Message{
			Level:   levelName(level),
			Message: message,
			Context: c.debugbar.redactMap(extra),
			AtMS:    c.ms(at),
		})
	}
}

// query records a query. The framework logs it once it has run, so it
// started its duration earlier.
func (c *collector) query(at time.Time, fields map[string]any) {
	duration := number(fields["duration_ms"])
	threshold := c.debugbar.cfg.SlowQueryMS
	started := at.Add(-time.Duration(duration * float64(time.Millisecond)))
	c.update(func(s *Snapshot) {
		if c.full(s, len(s.Queries)) {
			s.QueriesDrop++
			return
		}
		s.Queries = append(s.Queries, Query{
			SQL:        text(fields["sql"]),
			DurationMS: round(duration),
			Connection: text(fields["dialect"]),
			Slow:       threshold > 0 && duration >= float64(threshold),
			AtMS:       max(c.ms(started), 0),
		})
	})
}

// mail updates the email with the record's id, which the framework logs in
// several lines.
func (c *collector) mail(at time.Time, fields map[string]any, change func(m *Mail)) {
	id := text(fields["id"])
	c.update(func(s *Snapshot) {
		index, ok := c.mails[id]
		if !ok || id == "" {
			if c.full(s, len(s.Mail)) {
				return
			}
			s.Mail = append(s.Mail, Mail{ID: id, AtMS: c.ms(at)})
			index = len(s.Mail) - 1
			c.mails[id] = index
		}
		change(&s.Mail[index])
	})
}

// isClientRequest reports whether a record is the framework's line for an
// outgoing request: "GET https://api.example.com/rates 200" or
// "GET https://api.example.com/rates failed", with duration_ms.
func isClientRequest(message string, fields map[string]any) bool {
	if !has(fields, "duration_ms") || !has(fields, "status") && !has(fields, "error") {
		return false
	}
	method, rest, ok := strings.Cut(message, " ")

	return ok && method != "" && method == strings.ToUpper(method) && strings.Contains(rest, "://")
}

func (c *collector) clientRequest(at time.Time, message string, fields map[string]any) {
	method, rest, _ := strings.Cut(message, " ")
	url := rest
	if cut := strings.LastIndexByte(rest, ' '); cut > 0 {
		url = rest[:cut]
	}
	duration := number(fields["duration_ms"])
	started := at.Add(-time.Duration(duration * float64(time.Millisecond)))
	c.update(func(s *Snapshot) {
		if !c.full(s, len(s.HTTP)) {
			s.HTTP = append(s.HTTP, HTTPRequest{
				Method:     method,
				URL:        url,
				Status:     fields["status"],
				Error:      fields["error"],
				DurationMS: round(duration),
				AtMS:       max(c.ms(started), 0),
			})
		}
	})
}

// levelName names a level the way the toolbar colors it.
func levelName(level slog.Level) string {
	switch {
	case level >= slog.LevelError:
		return "error"
	case level >= slog.LevelWarn:
		return "warning"
	case level >= slog.LevelInfo:
		return "info"
	}

	return "debug"
}

// grouped nests attrs in groups.
func grouped(groups []string, attrs []slog.Attr) []slog.Attr {
	if len(groups) == 0 {
		return attrs
	}
	for _, name := range slices.Backward(groups) {
		attrs = []slog.Attr{slog.GroupAttrs(name, attrs...)}
	}

	return attrs
}

// put adds attr to fields as a plain value that encodes as JSON.
func put(fields map[string]any, attr slog.Attr) {
	value := attr.Value.Resolve()
	if attr.Key == "" && value.Kind() == slog.KindGroup {
		for _, inner := range value.Group() {
			put(fields, inner)
		}
		return
	}
	fields[attr.Key] = plain(value)
}

// plain returns value as a string, number, bool, or map.
func plain(value slog.Value) any {
	switch value.Kind() {
	case slog.KindString:
		return value.String()
	case slog.KindInt64:
		return value.Int64()
	case slog.KindUint64:
		return value.Uint64()
	case slog.KindFloat64:
		return value.Float64()
	case slog.KindBool:
		return value.Bool()
	case slog.KindDuration:
		return float64(value.Duration().Microseconds()) / 1000
	case slog.KindTime:
		return value.Time().UTC().Format(time.RFC3339Nano)
	case slog.KindGroup:
		group := map[string]any{}
		for _, attr := range value.Group() {
			put(group, attr)
		}
		return group
	}
	switch v := value.Any().(type) {
	case nil:
		return nil
	case error:
		return v.Error()
	case fmt.Stringer:
		return v.String()
	default:
		return fmt.Sprint(v)
	}
}

// has reports whether fields has key.
func has(fields map[string]any, key string) bool {
	_, ok := fields[key]

	return ok
}

// text returns v as a string, or "".
func text(v any) string {
	switch v := v.(type) {
	case nil:
		return ""
	case string:
		return v
	}

	return fmt.Sprint(v)
}

// number returns v as a float64, or 0.
func number(v any) float64 {
	switch n := v.(type) {
	case float64:
		return n
	case int64:
		return float64(n)
	case uint64:
		return float64(n)
	case int:
		return float64(n)
	}

	return 0
}
