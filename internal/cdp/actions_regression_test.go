package cdp

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"

	"github.com/mailru/easyjson"
)

// Records the actual protocol commands without connecting to a browser.
type actionProtocol struct {
	mu                       sync.Mutex
	occluder                 string
	mouseReleases, domClicks int
	keys                     []string
}

func (p *actionProtocol) respond(method string, params json.RawMessage) any {
	p.mu.Lock()
	defer p.mu.Unlock()
	var args struct {
		Expression string `json:"expression"`
		Type       string `json:"type"`
		Key        string `json:"key"`
	}
	_ = json.Unmarshal(params, &args)
	switch method {
	case "Runtime.evaluate":
		value := any(nil)
		switch {
		case strings.Contains(args.Expression, "dispatchEvent(ev)"):
			p.domClicks++
		case strings.Contains(args.Expression, "elementFromPoint"):
			value = p.occluder
		case strings.Contains(args.Expression, "getBoundingClientRect"):
			value = []float64{25, 30, 40, 20}
		}
		kind := "undefined"
		if value != nil {
			kind = "object"
			if _, ok := value.(string); ok {
				kind = "string"
			}
		}
		return map[string]any{"result": map[string]any{"type": kind, "value": value}}
	case "Input.dispatchMouseEvent":
		if args.Type == "mouseReleased" {
			p.mouseReleases++
		}
	case "Input.dispatchKeyEvent":
		if args.Type == "keyDown" {
			p.keys = append(p.keys, args.Key)
		}
	}
	return map[string]any{}
}
func (p *actionProtocol) Execute(ctx context.Context, method string, params easyjson.Marshaler, res easyjson.Unmarshaler) error {
	data, err := easyjson.Marshal(params)
	if err != nil {
		return err
	}
	response, err := json.Marshal(p.respond(method, data))
	if err != nil {
		return err
	}
	if res != nil {
		return easyjson.Unmarshal(response, res)
	}
	return nil
}
func actionDriver(t *testing.T, kind string, p *actionProtocol) Driver {
	t.Helper()
	f := startFakeCDP(t)
	f.respond = p.respond
	d, err := NewSessionDriver(context.Background(), f.server.URL)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = d.Close(context.Background()) })
	return d
}

func TestForceClickDeliversExactlyOneClick(t *testing.T) {
	for _, kind := range []string{"session"} {
		for _, occluder := range []string{"", "div.overlay"} {
			t.Run(kind+"/"+occluder, func(t *testing.T) {
				p := &actionProtocol{occluder: occluder}
				d := actionDriver(t, kind, p)
				if err := d.ClickForce(context.Background(), "#target"); err != nil {
					t.Fatal(err)
				}
				if occluder == "" {
					if p.mouseReleases != 1 || p.domClicks != 0 {
						t.Fatalf("unoccluded mouse=%d DOM=%d; want 1/0", p.mouseReleases, p.domClicks)
					}
				} else {
					if p.mouseReleases != 0 || p.domClicks != 1 {
						t.Fatalf("occluded mouse=%d DOM=%d; want 0/1", p.mouseReleases, p.domClicks)
					}
				}
			})
		}
	}
}
func TestPressNamedKeysAndRawCharacters(t *testing.T) {
	cases := []struct{ arg, want string }{
		{"Enter", "Enter"}, {"Tab", "Tab"}, {"Escape", "Escape"}, {"ArrowDown", "ArrowDown"}, {"ArrowUp", "ArrowUp"}, {"ArrowLeft", "ArrowLeft"}, {"ArrowRight", "ArrowRight"},
		{"Home", "Home"}, {"End", "End"}, {"Backspace", "Backspace"}, {"Delete", "Delete"}, {"Space", " "}, {"F1", "F1"}, {"F12", "F12"}, {"F24", "F24"},
		{"x", "x"}, {"\r", "Enter"}, {"\t", "Tab"}, {" ", " "},
	}
	for _, kind := range []string{"session"} {
		for _, c := range cases {
			t.Run(kind+"/"+c.arg, func(t *testing.T) {
				p := &actionProtocol{}
				d := actionDriver(t, kind, p)
				if err := d.Press(context.Background(), c.arg); err != nil {
					t.Fatal(err)
				}
				if len(p.keys) != 1 || p.keys[0] != c.want {
					t.Fatalf("keyDown=%q, want [%q]", p.keys, c.want)
				}
			})
		}
	}
}
