package cookies

import (
	"github.com/chromedp/cdproto/network"
	"net/url"
)

func DomainForURL(rawURL string) string {
	parsed, err := url.Parse(rawURL)
	if err != nil {
		return ""
	}
	if parsed.Hostname() != "" {
		return parsed.Hostname()
	}
	return rawURL
}

// ApplyDomain sets the Domain field for all cookies that don't have one,
// ensuring they're valid for the target URL's hostname.
func ApplyDomain(cookies []*network.CookieParam, targetURL string) {
	domain := DomainForURL(targetURL)
	if domain == "" {
		return
	}
	for _, c := range cookies {
		if c.Domain == "" {
			c.Domain = domain
		}
	}
}
