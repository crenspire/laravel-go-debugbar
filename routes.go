package debugbar

import (
	"net/http"

	"go.laravel.com/config"
	"go.laravel.com/routing"
	"go.laravel.com/web"
)

// routes serves the recorded requests to the toolbar. They run without the
// web group's session and CSRF middleware, so reading them changes nothing.
func (d *Debugbar) routes(route *routing.Router, _ *config.Config) {
	group := route.Prefix(d.cfg.Path).Name("debugbar.").Middleware(authorize{debugbar: d})
	group.Get("/requests", d.list).Name("requests")
	group.Get("/requests/{id}", d.show).Name("requests.show")
}

// authorize answers 404 Not Found to requests that Config.Gate doesn't let
// in, so the toolbar's routes don't announce themselves.
type authorize struct {
	debugbar *Debugbar
}

func (a authorize) Handle(r *web.Request, next web.Next) *web.Response {
	if !a.debugbar.allows(r) {
		return web.Abort(http.StatusNotFound)
	}

	return next(r)
}

// list answers GET {path}/requests with the recorded requests, newest first.
func (d *Debugbar) list(r *web.Request) *web.Response {
	return noStore(web.JSON(map[string]any{"requests": d.store.list()}))
}

// show answers GET {path}/requests/{id} with one recorded request.
func (d *Debugbar) show(r *web.Request) *web.Response {
	snap, ok := d.store.get(r.PathValue("id"))
	if !ok {
		return web.Abort(http.StatusNotFound)
	}

	return noStore(web.JSON(snap))
}

func noStore(res *web.Response) *web.Response {
	return res.WithHeader("Cache-Control", "no-store")
}
