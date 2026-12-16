package debugbar

import (
	"fmt"

	"go.laravel.com/auth"
	"go.laravel.com/web"
)

// RecordUser is web middleware that shows the logged-in user in the
// toolbar's Auth tab. Append it after the middleware that logs users in,
// which runs inside the debugbar's global middleware:
//
//	m.Web.Append(auth.Session[models.User]{}, debugbar.RecordUser[models.User]{})
//
// The user's fields come from its JSON encoding, with passwords, tokens, and
// secrets hidden.
type RecordUser[U any] struct{}

// Handle records the user who is logged in once the handler has run, or who
// was before it, for a request that logs them out.
func (RecordUser[U]) Handle(r *web.Request, next web.Next) *web.Response {
	c := collectorOf(r)
	if c == nil {
		return next(r)
	}
	before := describeUser[U](c, r)
	res := next(r)
	after := describeUser[U](c, r)
	if after == nil {
		after = before
	}
	c.update(func(s *Snapshot) {
		s.Auth = after
	})

	return res
}

// describeUser returns the logged-in user, or nil for a guest.
func describeUser[U any](c *collector, r *web.Request) (user *Auth) {
	id := auth.ID(r)
	if id == "" {
		return nil
	}
	user = &Auth{ID: id, Type: fmt.Sprintf("%T", *new(U))}
	defer func() {
		// A route that logs in another type of user has no U to show.
		_ = recover()
	}()
	if u := auth.User[U](r); u != nil {
		if fields, ok := plainValue(u).(map[string]any); ok {
			user.User = c.debugbar.redactMap(fields)
		}
	}

	return user
}
