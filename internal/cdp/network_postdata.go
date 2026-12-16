package cdp

import (
	"context"
	"github.com/chromedp/cdproto/network"
)

func (d *SessionDriver) GetRequestPostData(ctx context.Context, id network.RequestID) (string, error) {
	return network.GetRequestPostData(id).Do(d.ctx(ctx))
}
