# Debugbar

<!-- crenspire:header -->
[![Go Reference](https://pkg.go.dev/badge/github.com/crenspire/laravel-go-debugbar.svg)](https://pkg.go.dev/github.com/crenspire/laravel-go-debugbar) ![Laravel Go 0.4](https://img.shields.io/badge/Laravel%20Go-0.4-ff2d20) ![Go 1.27+](https://img.shields.io/badge/go-1.27%2B-00add8) [![License: MIT](https://img.shields.io/badge/license-MIT-blue.svg)](LICENSE)

Also available for Laravel Rust: [crenspire/laravel-rust-debugbar](https://github.com/crenspire/laravel-rust-debugbar).

<!-- crenspire:docs -->
**Documentation:** [crenspire.github.io/laravel-go-debugbar](https://crenspire.github.io/laravel-go-debugbar/)

- [Introduction](#introduction)
- [Installation](#installation)
    - [Showing the logged-in user](#showing-the-logged-in-user)
- [Configuration](#configuration)
    - [Collectors](#collectors)
    - [Who sees the toolbar](#who-sees-the-toolbar)
    - [Opening files in your editor](#opening-files-in-your-editor)
- [The toolbar](#the-toolbar)
- [Messages, dumps, and measures](#messages-dumps-and-measures)
- [AJAX requests and Inertia visits](#ajax-requests-and-inertia-visits)
- [Reading recorded requests](#reading-recorded-requests)
- [Testing](#testing)
- [Limitations](#limitations)

<a name="introduction"></a>
## Introduction

Debugbar adds a toolbar to the bottom of each page of your [Laravel Go](https://go.laravel.com) application while you develop, like [Laravel Debugbar](https://github.com/barryvdh/laravel-debugbar) does for PHP. It shows what the request did:

| Tab | What it shows |
| --- | --- |
| Messages | Log lines, and the values you `Dump`, with where you dumped them |
| Timeline | The request, its queries, outgoing requests, emails, events, and your own measures, on one waterfall |
| Exceptions | Each error the request reported, with its location and stack |
| Queries | Each query with its duration; duplicates, slow queries, and likely N+1 queries flagged; a copy button |
| Request | The method, URL, headers, query string, payload, cookies, and the response; the route, its handler, middleware, and parameters; a "Copy as cURL" button |
| Inertia | The page's component, URL, version, and each prop with its size, so heavy props stand out |
| Session | The session's data |
| Auth | The logged-in user |
| Mail | Each email, with an HTML and text preview when `MAIL_MAILER` is `log` |
| Events | Each event the request dispatched, with its fields |
| Cache | Each hit, miss, write, and removal, with the hit ratio |
| HTTP client | Each outgoing request, its status, and duration |
| Config | The application, the Go version, the framework's version, and the debugbar's settings |

The bar itself shows the request's duration, its query count and time, and the heap's size, and colors them when they cross a threshold. The toolbar follows your AJAX requests and Inertia visits, and keeps the last 100 requests in memory, so you can go back to the request before a redirect.

The toolbar is built with plain JavaScript in a shadow root, styled like shadcn/ui in light and dark mode, so it never clashes with your page's CSS.

> [!WARNING]
> Debugbar targets Laravel Go 0.4, which is a beta. It may break with framework releases until Laravel Go reaches 1.0.

> [!CAUTION]
> The toolbar shows queries, the session, headers, and the logged-in user. It is on by default only while `APP_DEBUG` is `true` and `APP_ENV` isn't `production`. Never turn it on where strangers can reach your application.

<a name="installation"></a>
## Installation

While crenspire's repositories are private, let Go fetch them with your SSH key:

```shell
go env -w GOPRIVATE=github.com/crenspire/*
git config --global url."git@github.com:".insteadOf "https://github.com/"
```

Add the module:

```shell
go get github.com/crenspire/laravel-go-debugbar
```

Then list the package in `bootstrap/app.go`:

```go
import "github.com/crenspire/laravel-go-debugbar"

Packages: []laravel.Package{
	debugbar.New(),
},
```

That's all. With `APP_DEBUG=true` in your `.env`, every HTML page gets the toolbar.

<a name="showing-the-logged-in-user"></a>
### Showing the logged-in user

The debugbar's middleware runs before your application logs users in, so it can't see them by itself. Append `RecordUser` to the web group after `auth.Session`, with your user model:

```go
Middleware: func(m *laravel.Middleware, cfg *config.Config) {
	m.Web.Append(auth.Session[models.User]{}, debugbar.RecordUser[models.User]{})
},
```

The Auth tab then shows the user's ID and fields, from the model's JSON encoding, with passwords, tokens, and secrets hidden.

<a name="configuration"></a>
## Configuration

Every setting has a variable, and a field of `debugbar.Config` you may change in code:

```go
debugbar.New(func(cfg *debugbar.Config) {
	cfg.Editor = "cursor"
	cfg.HiddenRequestParameters = append(cfg.HiddenRequestParameters, "ssn")
})
```

| Variable | Default | What it does |
| --- | --- | --- |
| `DEBUGBAR_ENABLED` | `APP_DEBUG`, but off in `production` | Turns the debugbar on |
| `DEBUGBAR_INJECT` | `true` | Adds the toolbar to HTML pages. Turn it off to record requests without it |
| `DEBUGBAR_PATH` | `/_debugbar` | Where the toolbar reads recorded requests from |
| `DEBUGBAR_CAPACITY` | `100` | How many requests to keep in memory |
| `DEBUGBAR_SLOW_QUERY_MS` | `100` | Queries at least this slow are marked slow |
| `DEBUGBAR_N_PLUS_ONE_THRESHOLD` | `5` | A select that runs this many times is flagged as a likely N+1 query; `0` turns it off |
| `DEBUGBAR_SLOW_REQUEST_MS` | `1000` | Requests at least this slow show their duration in red |
| `DEBUGBAR_EDITOR` | `vscode` | The editor that file locations open in; see below |
| `DEBUGBAR_EDITOR_BASE_PATH` | The application's base path | Where relative locations start, as your editor sees it |
| `DEBUGBAR_IGNORE_PATHS` | `/up`, `/favicon.ico`, `/build/*`, `/vendor/*`, `/storage/*` | Paths that aren't recorded, separated by commas; `*` matches the rest |

In code you may also set `HiddenRequestHeaders`, `HiddenRequestParameters` (any field with `password`, `token`, or `secret` in its name is hidden anyway), `MaxPayloadBytes` (64 KiB), `MaxEntries` (500 of each kind per request), and `Gate`.

<a name="collectors"></a>
### Collectors

Each kind of data can be turned off with its variable, such as `DEBUGBAR_COLLECT_QUERIES=false`: `MESSAGES`, `QUERIES`, `EXCEPTIONS`, `CACHE`, `MAIL`, `HTTP_CLIENT`, `EVENTS`, `SESSION`, `INERTIA`, and `MEMORY`.

<a name="who-sees-the-toolbar"></a>
### Who sees the toolbar

While the debugbar is on, every request gets the toolbar. To narrow it down, such as to your own machine, set a `Gate`. Requests it turns away are neither recorded nor shown the toolbar, and the toolbar's data answers them with 404:

```go
debugbar.New(func(cfg *debugbar.Config) {
	cfg.Gate = func(r *web.Request) bool {
		return r.IP() == "127.0.0.1" || r.IP() == "::1"
	}
})
```

The gate runs before your application logs users in, so it can't check the user.

<a name="opening-files-in-your-editor"></a>
### Opening files in your editor

File locations, such as where you called `Dump` or where an error happened, are links that open the file in your editor. Set `DEBUGBAR_EDITOR` to `vscode`, `vscode-insiders`, `cursor`, `windsurf`, `zed`, `sublime`, `phpstorm`, `idea`, `goland`, or a URL of your own with `{file}` and `{line}` in it. Set it to `none` for plain text.

If the application runs in a container or a VM, set `DEBUGBAR_EDITOR_BASE_PATH` to the project's folder on your machine.

<a name="the-toolbar"></a>
## The toolbar

Click a tab to open its panel, or click it again to close it. Drag the panel's top edge to resize it. Every panel has a filter box. The button with the request's method and path lists recent requests, and switches between them. The minus button shrinks the toolbar to a small button in the corner, which shows a red dot when the request had errors.

Press <kbd>Alt</kbd> + <kbd>Shift</kbd> + <kbd>D</kbd> to open or close the panel. The toolbar remembers its state, tab, and height in `localStorage`.

The toolbar follows the page's theme: it turns dark when `<html>` has the `dark` class, as the starter kits do, or when your system prefers dark mode.

<a name="messages-dumps-and-measures"></a>
## Messages, dumps, and measures

Every line your application logs during a request shows in the Messages tab, at every level, even below `LOG_LEVEL`. You may also add messages that only the toolbar shows:

```go
debugbar.Info(r, "Applying the discount.", "code", code, "cents", cents)
debugbar.Warning(r, "No stock left.", "product", product.ID)
```

`Dump` shows any value as a tree you can expand, with where you called it:

```go
debugbar.Dump(r, filters, "filters")
```

Measures add spans of your own to the timeline:

```go
err := debugbar.Measure(r, "Build the report", func() error {
	return report.Build(r)
})

debugbar.StartMeasure(r, "Render the chart")
// ...
debugbar.StopMeasure(r, "Render the chart")
```

These functions take any context of the request, such as `r`, and do nothing outside a recorded request, so calls left in code are harmless in production.

<a name="ajax-requests-and-inertia-visits"></a>
## AJAX requests and Inertia visits

Every recorded response, HTML or not, has an `X-Debugbar-Id` header. The toolbar watches the page's `fetch` and `XMLHttpRequest` calls for it, so when you follow an Inertia link the toolbar switches to the visit's request, with its page and props. Other AJAX requests switch it too while **Follow AJAX** is on, in the recent requests menu; otherwise they wait in that menu with a count.

A redirect, such as after a form submission, leaves its request in the recent requests menu, so you can open the POST that led to the page.

<a name="reading-recorded-requests"></a>
## Reading recorded requests

The toolbar reads two routes, which you may call yourself, such as from a test or a script:

| Route | Answers with |
| --- | --- |
| `GET /_debugbar/requests` | `{"requests": [...]}`, a summary of each kept request, newest first |
| `GET /_debugbar/requests/{id}` | Everything recorded about one request |

In Go, `debugbar.From(ctx).Requests()` and `.Request(id)` return the same.

Recorded requests live in the process's memory, so a restart, such as when `air` rebuilds your application, forgets them.

<a name="testing"></a>
## Testing

`laraveltest` opens the test database with `laravel.Options.Logger`, which Laravel doesn't wrap with package log handlers. To see queries in tests, wrap the logger with the debugbar's `LogHandler`:

```go
bar := debugbar.New()
client := laraveltest.New(t, laravel.Options{
	Packages: []laravel.Package{bar},
	Logger:   slog.New(bar.LogHandler(slog.NewTextHandler(t.Output(), nil))),
}, laraveltest.Env(map[string]string{"DEBUGBAR_ENABLED": "true"}))

res := client.Get("/dashboard")
snapshot, _ := bar.Request(res.Header.Get("X-Debugbar-Id"))
if len(snapshot.Queries) > 10 {
	t.Errorf("the dashboard ran %d queries", len(snapshot.Queries))
}
```

Run the package's own tests with `go mod tidy && go test ./...`.

<a name="limitations"></a>
## Limitations

Laravel Go 0.4 doesn't let a package see everything, so the debugbar doesn't show:

- **Query bindings.** Laravel leaves bound values out of its query log line on purpose.
- **Rendered views** and **gate checks**, which the framework doesn't log.
- **Queued jobs**, which run in a worker, not the request. Their emails show when they're sent from the request.
- **The user** without `RecordUser`; see [Showing the logged-in user](#showing-the-logged-in-user).
- **Streamed responses and files**, which get the `X-Debugbar-Id` header but not the toolbar.
- **Memory per request.** Go shares its heap between requests, so the bar shows the heap's size after the request, not what the request used.

## More packages

This package is one of crenspire's community packages for Laravel Go. See them all at [github.com/crenspire](https://github.com/crenspire).

## License

MIT. See [LICENSE](LICENSE).
