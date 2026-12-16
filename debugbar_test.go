package debugbar_test

import (
	"log/slog"
	"strings"
	"testing"

	"go.laravel.com/web"

	"github.com/crenspire/laravel-go-debugbar"
)

func TestAnHTMLPageGetsTheToolbarAndItsRequestIsRecorded(t *testing.T) {
	client, bar := newApp(t)
	// laraveltest doesn't make the application's logger the default, as a
	// running application does, so the test routes slog's default through the
	// debugbar itself.
	previous := slog.Default()
	slog.SetDefault(slog.New(bar.LogHandler(slog.NewTextHandler(t.Output(), nil))))
	t.Cleanup(func() { slog.SetDefault(previous) })

	res := client.Get("/page").AssertOK()

	id := res.Header.Get("X-Debugbar-Id")
	if !strings.Contains(res.Body, `data-debugbar-id="`+id+`"`) || !strings.Contains(res.Body, "/vendor/debugbar/debugbar.js") {
		t.Fatalf("the page has no toolbar:\n%s", res.Body)
	}
	if strings.Index(res.Body, "debugbar.js") > strings.Index(res.Body, "</body>") {
		t.Error("the toolbar's script isn't before </body>")
	}

	snap := snapshot(t, bar, id)
	equal(t, "method", snap.Method, "GET")
	equal(t, "uri", snap.URI, "/page")
	equal(t, "status", snap.Status, 200)
	if snap.Route == nil || snap.Route.URI != "/page" {
		t.Errorf("got route %+v, want /page", snap.Route)
	}

	var logged, dumped bool
	for _, message := range snap.Messages {
		if message.Message == "Showing the page." && message.Level == "info" && message.Context["page"] != nil {
			logged = true
		}
		if message.Level == "dump" && message.Message == "filters" && strings.HasSuffix(strings.Split(message.Location, ":")[0], "helpers_test.go") {
			dumped = true
		}
	}
	if !logged || !dumped {
		t.Errorf("got messages %+v, want the log line and the dump", snap.Messages)
	}

	if len(snap.Queries) == 0 || !strings.Contains(snap.Queries[len(snap.Queries)-1].SQL, "products") {
		t.Errorf("got queries %+v, want the count of products", snap.Queries)
	}
	if len(snap.Measures) != 1 || snap.Measures[0].Label != "Build the page" {
		t.Errorf("got measures %+v, want Build the page", snap.Measures)
	}

	equal(t, "session theme", snap.Session["theme"], any("dark"))
	equal(t, "session token", snap.Session["api_token"], any("********"))

	if len(snap.Events) != 1 || !strings.HasSuffix(snap.Events[0].Name, "OrderPlaced") {
		t.Fatalf("got events %+v, want OrderPlaced", snap.Events)
	}
	payload := snap.Events[0].Payload.(map[string]any)
	equal(t, "event order", payload["OrderID"], any(float64(7)))
	equal(t, "event secret", payload["Secret"], any("********"))
}

func TestAJSONResponseIsRecordedWithoutTheToolbarAndWithSecretsHidden(t *testing.T) {
	client, bar := newApp(t)

	res := client.WithHeader("Authorization", "Bearer abc").
		PostJSON("/api/orders?api_key=k", map[string]any{"item": "book", "password": "hunter2", "nested": map[string]any{"token": "t"}}).
		AssertCreated()

	if strings.Contains(res.Body, "debugbar") {
		t.Errorf("a JSON response got the toolbar: %s", res.Body)
	}
	snap := snapshot(t, bar, res.Header.Get("X-Debugbar-Id"))
	equal(t, "uri", snap.URI, "/api/orders?api_key=%2A%2A%2A%2A%2A%2A%2A%2A")
	equal(t, "authorization", snap.Request.Headers["authorization"], "********")
	payload := snap.Request.Payload.(map[string]any)
	equal(t, "item", payload["item"], any("book"))
	equal(t, "password", payload["password"], any("********"))
	equal(t, "nested token", payload["nested"].(map[string]any)["token"], any("********"))
	equal(t, "status", snap.Response.Status, 201)
	if len(snap.Messages) == 0 || snap.Messages[0].Message != "Placing an order." {
		t.Errorf("got messages %+v, want the debugbar.Info line", snap.Messages)
	}
}

func TestRepeatedQueriesAreAllRecorded(t *testing.T) {
	client, bar := newApp(t)

	res := client.Get("/api/products").AssertOK()

	snap := snapshot(t, bar, res.Header.Get("X-Debugbar-Id"))
	if len(snap.Queries) != 6 {
		t.Fatalf("got %d queries, want 6", len(snap.Queries))
	}
	if snap.Queries[0].SQL != snap.Queries[5].SQL {
		t.Errorf("the repeated queries differ: %q, %q", snap.Queries[0].SQL, snap.Queries[5].SQL)
	}
	equal(t, "n+1 threshold", snap.Thresholds.NPlusOne, 5)
}

func TestReportedErrorsAreRecorded(t *testing.T) {
	client, bar := newApp(t)

	res := client.Get("/api/boom").AssertInternalServerError()

	snap := snapshot(t, bar, res.Header.Get("X-Debugbar-Id"))
	if len(snap.Exceptions) != 1 {
		t.Fatalf("got exceptions %+v, want 1", snap.Exceptions)
	}
	if !strings.Contains(snap.Exceptions[0].Message, "payment gateway") {
		t.Errorf("got message %q", snap.Exceptions[0].Message)
	}
}

func TestAnInertiaVisitIsRecordedWithItsPage(t *testing.T) {
	client, bar := newApp(t)

	res := client.WithHeader("X-Inertia", "true").WithHeader("X-Inertia-Version", "v1").Get("/inertia/home").AssertOK()

	snap := snapshot(t, bar, res.Header.Get("X-Debugbar-Id"))
	equal(t, "inertia request", snap.InertiaRequest, true)
	equal(t, "ajax", snap.AJAX, true)
	if snap.Inertia == nil || snap.Inertia["component"] != "Home" {
		t.Errorf("got page %+v, want the Home component", snap.Inertia)
	}
}

func TestTheToolbarReadsRecordedRequests(t *testing.T) {
	client, _ := newApp(t)

	first := client.Get("/api/products").Header.Get("X-Debugbar-Id")
	second := client.Get("/api/boom").Header.Get("X-Debugbar-Id")

	client.Get("/_debugbar/requests").AssertOK().
		AssertJSONCount("requests", 2).
		AssertJSONPath("requests.0.id", second).
		AssertJSONPath("requests.1.id", first).
		AssertJSONPath("requests.0.exceptions", float64(1)).
		AssertHeader("Cache-Control", "no-store")
	client.Get("/_debugbar/requests/"+first).AssertOK().AssertJSONPath("uri", "/api/products")
	client.Get("/_debugbar/requests/missing").AssertNotFound()

	// Reading them isn't recorded.
	client.Get("/_debugbar/requests").AssertOK().AssertJSONCount("requests", 2).AssertHeaderMissing("X-Debugbar-Id")
}

func TestTheOldestRequestsAreForgotten(t *testing.T) {
	client, bar := newApp(t, func(cfg *debugbar.Config) { cfg.Capacity = 2 })

	first := client.Get("/api/products").Header.Get("X-Debugbar-Id")
	client.Get("/api/products")
	client.Get("/api/products")

	if _, ok := bar.Request(first); ok {
		t.Error("the oldest request is still kept")
	}
	equal(t, "kept", len(bar.Requests()), 2)
}

func TestTheGateHidesTheToolbarAndTheRecordedRequests(t *testing.T) {
	client, bar := newApp(t, func(cfg *debugbar.Config) {
		cfg.Gate = func(r *web.Request) bool { return r.Header.Get("X-Developer") == "yes" }
	})

	client.Get("/page").AssertOK().AssertHeaderMissing("X-Debugbar-Id").AssertDontSee("debugbar.js")
	client.Get("/_debugbar/requests").AssertNotFound()
	equal(t, "recorded", len(bar.Requests()), 0)

	client.WithHeader("X-Developer", "yes").Get("/page").AssertOK().AssertHeaderPresent("X-Debugbar-Id")
}

func TestTheDebugbarIsOffOutsideDebugMode(t *testing.T) {
	client, bar := newAppWithEnv(t, map[string]string{"APP_DEBUG": "false"})

	client.Get("/page").AssertOK().AssertHeaderMissing("X-Debugbar-Id").AssertDontSee("debugbar.js")
	client.Get("/_debugbar/requests").AssertNotFound()
	equal(t, "enabled", bar.Config().Enabled, false)
}

func TestInjectingCanBeTurnedOff(t *testing.T) {
	client, _ := newAppWithEnv(t, map[string]string{"DEBUGBAR_ENABLED": "true", "DEBUGBAR_INJECT": "false"})

	client.Get("/page").AssertOK().AssertHeaderPresent("X-Debugbar-Id").AssertDontSee("debugbar.js")
}

func TestMessagesOutsideARequestAreIgnored(t *testing.T) {
	_, _ = newApp(t)

	// Nothing records these, and nothing panics.
	debugbar.Info(t.Context(), "No request.")
	debugbar.Dump(t.Context(), 1)
	debugbar.StopMeasure(t.Context(), "never started")
}
