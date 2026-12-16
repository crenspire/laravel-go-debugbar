package debugbar_test

import (
	"context"
	"errors"
	"log/slog"
	"testing"

	laravel "go.laravel.com"
	"go.laravel.com/config"
	"go.laravel.com/db"
	"go.laravel.com/db/sqlite"
	"go.laravel.com/event"
	"go.laravel.com/inertia"
	"go.laravel.com/laraveltest"
	"go.laravel.com/routing"
	"go.laravel.com/schema"
	"go.laravel.com/web"

	"github.com/crenspire/laravel-go-debugbar"
)

// OrderPlaced is the test application's event.
type OrderPlaced struct {
	OrderID int
	Secret  string
}

// newApp builds the test application with the debugbar on, and returns the
// package too, so tests can read what it recorded.
func newApp(t testing.TB, configure ...func(cfg *debugbar.Config)) (*laraveltest.Client, *debugbar.Debugbar) {
	t.Helper()

	return newAppWithEnv(t, map[string]string{"DEBUGBAR_ENABLED": "true"}, configure...)
}

func newAppWithEnv(t testing.TB, env map[string]string, configure ...func(cfg *debugbar.Config)) (*laraveltest.Client, *debugbar.Debugbar) {
	t.Helper()

	vars := map[string]string{"DATABASE_URL": "sqlite::memory:"}
	for key, value := range env {
		vars[key] = value
	}
	bar := debugbar.New(configure...)
	// laraveltest opens the test database with Options.Logger, which Laravel
	// doesn't wrap with package log handlers, so the debugbar observes it here.
	client := laraveltest.New(t, laravel.Options{
		Drivers:  []db.Driver{sqlite.Driver},
		Packages: []laravel.Package{bar},
		Logger:   slog.New(bar.LogHandler(slog.NewTextHandler(t.Output(), nil))),
		Migrations: []db.Migration{
			{Name: "0001_01_01_000000_create_test_tables", Run: createTables},
		},
		Middleware: func(m *laravel.Middleware, _ *config.Config) {
			m.Web.Append(inertia.Middleware{Version: func(*web.Request) string { return "v1" }})
		},
		Routes: laravel.Routes{Web: webRoutes, API: apiRoutes},
	}, laraveltest.Env(vars), laraveltest.RefreshDatabase)

	return client, bar
}

func createTables(ctx context.Context) error {
	return schema.Create(ctx, "products", func(table *schema.Blueprint) {
		table.ID()
		table.String("name")
	})
}

func webRoutes(route *routing.Router, _ *config.Config) {
	route.Get("/page", func(r *web.Request) *web.Response {
		slog.InfoContext(r, "Showing the page.", "page", 1)
		debugbar.Dump(r, map[string]any{"filter": "new"}, "filters")
		r.Session().Put("theme", "dark")
		r.Session().Put("api_token", "abc")
		if err := debugbar.Measure(r, "Build the page", func() error {
			_, err := db.Table("products").Count(r)
			return err
		}); err != nil {
			return web.Fail(err)
		}
		if err := event.Dispatch(r, OrderPlaced{OrderID: 7, Secret: "s3"}); err != nil {
			return web.Fail(err)
		}

		return web.HTML("<!doctype html><html><head></head><body><h1>Hello</h1></body></html>")
	})
	route.Inertia("/inertia/home", "Home")
}

func apiRoutes(route *routing.Router, _ *config.Config) {
	route.Post("/orders", func(r *web.Request) *web.Response {
		debugbar.Info(r, "Placing an order.", "item", "book")

		return web.Created(map[string]any{"id": 7})
	})
	route.Get("/products", func(r *web.Request) *web.Response {
		for range 6 {
			if _, err := db.Table("products").WhereEq("id", 1).Get[map[string]any](r); err != nil {
				return web.Fail(err)
			}
		}

		return web.JSON([]string{})
	})
	route.Get("/boom", func(r *web.Request) *web.Response {
		return web.Fail(errors.New("the payment gateway timed out"))
	})
}

// snapshot returns what the debugbar recorded for a response.
func snapshot(t testing.TB, bar *debugbar.Debugbar, id string) *debugbar.Snapshot {
	t.Helper()

	if id == "" {
		t.Fatal("the response has no X-Debugbar-Id header")
	}
	snap, ok := bar.Request(id)
	if !ok {
		t.Fatalf("no recorded request %s", id)
	}

	return snap
}

func equal[T comparable](t testing.TB, what string, got, want T) {
	t.Helper()

	if got != want {
		t.Errorf("%s: got %v, want %v", what, got, want)
	}
}
