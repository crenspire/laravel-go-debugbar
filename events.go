package debugbar

import (
	"context"
	"fmt"
	"time"
)

// eventDispatched records each event the application dispatches during a
// recorded request, with its fields.
func (d *Debugbar) eventDispatched(ctx context.Context, e any) error {
	c := collectorOf(ctx)
	if c == nil || e == nil {
		return nil
	}
	name := fmt.Sprintf("%T", e)
	payload := d.redact(plainValue(e))
	at := c.ms(time.Now())
	c.update(func(s *Snapshot) {
		if s.Events != nil && !c.full(s, len(s.Events)) {
			s.Events = append(s.Events, Event{Name: name, Payload: payload, AtMS: at})
		}
	})

	return nil
}
