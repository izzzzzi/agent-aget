package cdp

import (
	"context"
	"github.com/chromedp/cdproto/log"
	"github.com/chromedp/cdproto/runtime"
)

// EnableConsole opts in to Runtime and Log subscriptions for diagnostics.
func (d *SessionDriver) EnableConsole(ctx context.Context) error {
	if err := runtime.Enable().Do(d.ctx(ctx)); err != nil {
		return err
	}
	return log.Enable().Do(d.ctx(ctx))
}
