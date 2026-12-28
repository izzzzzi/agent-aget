package cdp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	cdptarget "github.com/chromedp/cdproto/target"
)

// NewChromeDPDriver retains the CLI constructor seam and uses the single native driver.
func NewChromeDPDriver(parent context.Context, debugURL string) (Driver, error) {
	return NewSessionDriver(parent, debugURL)
}

type pageTarget struct {
	ID                   string `json:"id"`
	Type                 string `json:"type"`
	URL                  string `json:"url"`
	Title                string `json:"title"`
	WebSocketDebuggerURL string `json:"webSocketDebuggerUrl"`
}

func FetchFirstPageTargetID(ctx context.Context, debugURL string) (cdptarget.ID, error) {
	target, err := fetchFirstPageTarget(ctx, debugURL)
	if err != nil {
		return "", err
	}
	return cdptarget.ID(target.ID), nil
}

func fetchPageTarget(ctx context.Context, debugURL, targetID string) (pageTarget, error) {
	if targetID == "" {
		return fetchFirstPageTarget(ctx, debugURL)
	}
	targets, err := fetchPageTargets(ctx, debugURL)
	if err != nil {
		return pageTarget{}, err
	}
	for _, candidate := range targets {
		if candidate.ID == targetID && candidate.Type == "page" {
			return candidate, nil
		}
	}
	return pageTarget{}, fmt.Errorf("page target %s not found at %s", targetID, strings.TrimRight(debugURL, "/")+"/json/list")
}

func fetchFirstPageTarget(ctx context.Context, debugURL string) (pageTarget, error) {
	targets, err := fetchPageTargets(ctx, debugURL)
	if err != nil {
		return pageTarget{}, err
	}
	for _, candidate := range targets {
		if candidate.Type == "page" && candidate.ID != "" && candidate.URL != "about:blank" {
			return candidate, nil
		}
	}
	for _, candidate := range targets {
		if candidate.Type == "page" && candidate.ID != "" {
			return candidate, nil
		}
	}
	return pageTarget{}, fmt.Errorf("no page target found at %s", strings.TrimRight(debugURL, "/")+"/json/list")
}

func WaitForPageURL(ctx context.Context, debugURL, pageURL string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	var lastErr error
	for {
		targets, err := fetchPageTargets(ctx, debugURL)
		if err == nil {
			hasReadyPage := false
			for _, candidate := range targets {
				if candidate.Type != "page" || candidate.ID == "" || candidate.URL == "" || candidate.URL == "about:blank" {
					continue
				}
				if pageURL == "" || candidate.URL == pageURL {
					return nil
				}
				hasReadyPage = true
			}
			if hasReadyPage {
				return nil
			}
			lastErr = fmt.Errorf("page target for %s not ready", pageURL)
		} else {
			lastErr = err
		}

		timer := time.NewTimer(100 * time.Millisecond)
		select {
		case <-ctx.Done():
			timer.Stop()
			if lastErr != nil {
				return lastErr
			}
			return ctx.Err()
		case <-timer.C:
		}
	}
}

func fetchPageTargets(ctx context.Context, debugURL string) ([]pageTarget, error) {
	url := strings.TrimRight(debugURL, "/") + "/json/list"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("devtools target list returned %s", resp.Status)
	}
	var targets []pageTarget
	if err := json.NewDecoder(resp.Body).Decode(&targets); err != nil {
		return nil, err
	}
	return targets, nil
}

const snapshotCandidatesExpr = `Array.from(document.querySelectorAll('a,button,input,textarea,select,[role=button],[role=link],[role=option],[role=checkbox],[role=radio],[role=switch],[role=menuitem],[role=listbox],[role=listitem],[tabindex],[onclick],div[data-group-id],span[data-id]')).slice(0, 200)`

func snapshotReadyExpr() string {
	// Loaded forms and icon links can be usable without any rendered text.
	return `(` + readableBodyExpr() + `) || (` + readyStateExpr() + ` && ` + snapshotCandidatesExpr + `.some(el => {
	  if (!el.checkVisibility?.({opacityProperty:true, visibilityProperty:true}) || el.closest('[aria-hidden=true i],[inert]')) return false;
	  const rect = el.getBoundingClientRect();
	  return rect.width > 0 && rect.height > 0;
	}))`
}

func snapshotScript(selector string) string {
	encoded, _ := json.Marshal(selector)
	return `((selector) => {
	  const cssEscape = (value) => {
	    if (window.CSS && CSS.escape) return CSS.escape(value);
	    return String(value).replace(/\\/g, '\\\\').replace(/"/g, '\\"');
	  };
	  const cssStringEscape = (value) => (
	    String(value)
	      .replace(/\\/g, '\\\\')
	      .replace(/"/g, '\\"')
	      .replace(/\n/g, '\\A ')
	      .replace(/\r/g, '\\D ')
	      .replace(/\f/g, '\\C ')
	  );
	  const pointsToElement = (selector, el) => {
	    try {
	      return document.querySelector(selector) === el;
	    } catch {
	      return false;
	    }
	  };
	  const uniqueElement = (selector, el) => {
	    try {
	      const matches = document.querySelectorAll(selector);
	      return matches.length === 1 && matches[0] === el;
	    } catch {
	      return false;
	    }
	  };
	  const selectorFor = (el) => {
	    if (el.id) {
	      const selector = '#' + cssEscape(el.id);
	      if (uniqueElement(selector, el)) return selector;
	    }
	    const testid = el.getAttribute('data-testid');
	    if (testid) {
	      const selector = '[data-testid="' + cssStringEscape(testid) + '"]';
	      if (uniqueElement(selector, el)) return selector;
	    }
	    const name = el.getAttribute('name');
	    if (name) {
	      const selector = el.tagName.toLowerCase() + '[name="' + cssStringEscape(name) + '"]';
	      if (uniqueElement(selector, el)) return selector;
	    }
	    const parts = [];
	    let current = el;
	    while (current && current.nodeType === Node.ELEMENT_NODE) {
	      const tag = current.tagName;
	      let part = tag.toLowerCase();
	      const parent = current.parentElement;
	      if (parent) {
	        const children = parent.children;
	        let count = 0, index = 0;
	        for (let i = 0; i < children.length; i++) {
	          const child = children[i];
	          if (child.tagName !== tag) continue;
	          count++;
	          if (child === current) index = count;
	          // Only the first match needs a lookahead to distinguish a unique tag.
	          if (index && count > 1) break;
	        }
	        if (count > 1) part += ':nth-of-type(' + index + ')';
	      }
	      parts.unshift(part);
	      current = parent;
	    }
	    const selector = parts.join(' > ');
	    return pointsToElement(selector, el) ? selector : '';
	  };
	  const visible = (el) => {
	    const rect = el.getBoundingClientRect();
	    const style = window.getComputedStyle(el);
	    return rect.width > 0 && rect.height > 0 && style.visibility !== 'hidden' && style.display !== 'none';
	  };
	  const enabled = (el) => !el.disabled && el.getAttribute('aria-disabled') !== 'true';
	  const kindFor = (el) => {
	    const role = (el.getAttribute('role') || '').toLowerCase();
	    const tag = (el.tagName || '').toLowerCase();
	    if (role === 'button' || tag === 'button') return 'button';
	    if (role === 'link' || tag === 'a') return 'link';
	    if (tag === 'select') return 'select';
	    if (tag === 'input' || tag === 'textarea') return 'input';
	    return role || tag;
	  };
	  const textFor = (el) => {
	    const tag = (el.tagName || '').toLowerCase();
	    if (tag === 'input' || tag === 'textarea' || tag === 'select') {
	      return (
	        el.getAttribute('aria-label') ||
	        el.getAttribute('placeholder') ||
	        el.getAttribute('name') ||
	        ''
	      ).trim().slice(0, 200);
	    }
	    return (
	      el.innerText || el.getAttribute('aria-label') || el.getAttribute('placeholder') || ''
	    ).trim().slice(0, 200);
	  };
	  // Keep identity off the DOM and let detached nodes be collected.
      const key = Symbol.for('aget.snapshot.nodes');
      const nodes = document[key] ??= new WeakMap();
      const identity = el => {
        const signature = JSON.stringify([location.href,kindFor(el),textFor(el),el.href,el.type,el.name,el.getAttribute("aria-label"),el.formAction,el.form?.action]);
        let entry = nodes.get(el);
        if (!entry || entry.signature !== signature) {
          entry = {signature, id: Array.from(crypto.getRandomValues(new Uint32Array(4))).join('-')};
          nodes.set(el, entry);
        }
        return entry.id;
      };
      if (selector) {
        const el = document.querySelector(selector);
        return el ? identity(el) : '';
      }
      const selected = ` + snapshotCandidatesExpr + `;
      return JSON.stringify({url:location.href,title:document.title,identities:selected.map(identity),elements:selected.map((el, index) => ({
	    ref: '@e' + (index + 1),
	    kind: kindFor(el),
	    selector: selectorFor(el),
	    text: textFor(el),
	    href: el.href || '',
	    type: el.getAttribute('type') || '',
	    name: el.getAttribute('name') || '',
	    visible: visible(el),
	    enabled: enabled(el)
	  }))});
	})(` + string(encoded) + `)`
}

var ErrElementOccluded = errors.New("element is occluded by another element")

func buildAnnotationScript(elements []Element) string {
	script := `(() => {
	  const markers = [];
	  const els = ` + elementJSON(elements) + `;
	  els.forEach((el, i) => {
	    try {
	      const node = document.querySelector(el.selector);
	      if (!node) return;
	      const r = node.getBoundingClientRect();
	      if (r.width === 0 || r.height === 0) return;
	      const m = document.createElement('div');
	      m.id = '_ag_ann_' + i;
	      m.textContent = el.ref || '@' + (i + 1);
	      Object.assign(m.style, {
	        position: 'fixed',
	        left: r.left + 'px',
	        top: r.top + 'px',
	        zIndex: 2147483647,
	        pointerEvents: 'none',
	        background: 'rgba(0,120,215,0.8)',
	        color: '#fff',
	        font: 'bold 13px/1.4 monospace',
	        padding: '2px 5px',
	        borderRadius: '3px',
	        whiteSpace: 'nowrap',
	      });
	      document.body.appendChild(m);
	      markers.push(m.id);
	    } catch(e) {}
	  });
	  return markers;
	})()`
	return script
}

type annElement struct {
	Ref      string `json:"ref"`
	Selector string `json:"selector"`
}

func elementJSON(elements []Element) string {
	ae := make([]annElement, 0, len(elements))
	for _, e := range elements {
		if e.Selector != "" {
			ae = append(ae, annElement{Ref: e.Ref, Selector: e.Selector})
		}
	}
	b, _ := json.Marshal(ae)
	return string(b)
}

func cleanupScript(ids []string) string {
	script := `(() => {
	  ["` + strings.Join(ids, `","`) + `"].forEach(function(id) {
	    var m = document.getElementById(id);
	    if (m) m.remove();
	  });
	})()`
	return script
}

func isTransientPageReadinessError(err error) bool {
	if err == nil {
		return false
	}
	message := err.Error()
	return strings.Contains(message, "Execution context was destroyed") ||
		strings.Contains(message, "Cannot take screenshot with 0 width") ||
		strings.Contains(message, "Cannot take screenshot with 0 height")
}

func writeScreenshot(path string, body []byte) error {
	dir := filepath.Dir(path)
	tmp, err := os.CreateTemp(dir, ".screenshot-*")
	if err != nil {
		return err
	}
	tmpPath := tmp.Name()
	defer os.Remove(tmpPath)

	if _, err := tmp.Write(body); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpPath, path); err != nil {
		return err
	}
	return os.Chmod(path, 0o600)
}
