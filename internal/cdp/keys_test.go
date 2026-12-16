package cdp

import (
	"testing"

	"github.com/chromedp/cdproto/input"
)

func TestPressKeyMapsNames(t *testing.T) {
	for name, want := range map[string]string{
		"enter": keyEnter, "return": keyEnter, "tab": keyTab,
		"escape": keyEscape, "esc": keyEscape,
		"arrowdown": keyArrowDown, "arrowup": keyArrowUp,
		"arrowleft": keyArrowLeft, "arrowright": keyArrowRight,
		"home": keyHome, "end": keyEnd,
		"backspace": keyBackspace, "delete": keyDelete,
		"space": " ", "pageup": keyPageUp, "pagedown": keyPageDown,
	} {
		if got := pressKey(name); got != want {
			t.Errorf("pressKey(%q) = %q, want %q", name, got, want)
		}
	}
	for n, want := range map[int]rune{1: 0x0801, 2: 0x0802, 12: 0x080c, 24: 0x0818} {
		got := pressKey("F" + itoa(n))
		if got != string(want) {
			t.Errorf("pressKey(F%d) = %#U, want %#U", n, []rune(got)[0], want)
		}
	}
	if got := pressKey("x"); got != "x" {
		t.Errorf("pressKey(x) = %q, want passthrough", got)
	}
}

func itoa(n int) string {
	if n >= 10 {
		return string(rune('0'+n/10)) + string(rune('0'+n%10))
	}
	return string(rune('0' + n))
}

func TestEncodeKeyEnter(t *testing.T) {
	events := encodeKey('\r')
	if len(events) != 2 {
		t.Fatalf("events = %d, want 2", len(events))
	}
	down, up := events[0], events[1]
	if down.Type != input.KeyDown || up.Type != input.KeyUp {
		t.Fatalf("types = %v/%v", down.Type, up.Type)
	}
	if down.Key != "Enter" || down.Code != "Enter" {
		t.Fatalf("key/code = %q/%q", down.Key, down.Code)
	}
	if down.WindowsVirtualKeyCode != 13 {
		t.Fatalf("windows code = %d, want 13", down.WindowsVirtualKeyCode)
	}
	if down.Text != "\r" || down.UnmodifiedText != "\r" {
		t.Fatalf("enter must carry text: %q/%q", down.Text, down.UnmodifiedText)
	}
	if up.Key != "Enter" {
		t.Fatalf("keyup key = %q", up.Key)
	}
}

func TestEncodeKeyTabAndEscapeAndBackspace(t *testing.T) {
	for r, wantKey := range map[rune]string{'\t': "Tab", 0x001b: "Escape", '\b': "Backspace", 0x007f: "Delete"} {
		events := encodeKey(r)
		if len(events) != 2 {
			t.Fatalf("%#U: events = %d, want 2", r, len(events))
		}
		if events[0].Key != wantKey || events[0].Code != wantKey {
			t.Fatalf("%#U: key/code = %q/%q", r, events[0].Key, events[0].Code)
		}
		if events[0].Text != "" {
			t.Fatalf("%#U: must not carry text, got %q", r, events[0].Text)
		}
	}
}

func TestEncodeKeyArrowsAndFunctionKeys(t *testing.T) {
	arrows := map[rune]string{0x0301: "ArrowDown", 0x0304: "ArrowUp", 0x0302: "ArrowLeft", 0x0303: "ArrowRight"}
	for r, want := range arrows {
		events := encodeKey(r)
		if events[0].Key != want || events[0].Code != want {
			t.Fatalf("%#U: key/code = %q/%q, want %s", r, events[0].Key, events[0].Code, want)
		}
	}
	for n, r := range map[int]rune{1: 0x0801, 12: 0x080c, 24: 0x0818} {
		events := encodeKey(r)
		want := "F" + itoa(n)
		if events[0].Key != want || events[0].Code != want {
			t.Fatalf("%s: key/code = %q/%q", want, events[0].Key, events[0].Code)
		}
		if events[0].WindowsVirtualKeyCode != int64(111+n) {
			t.Fatalf("%s: windows code = %d", want, events[0].WindowsVirtualKeyCode)
		}
	}
}

func TestEncodeKeyASCII(t *testing.T) {
	events := encodeKey('a')
	down := events[0]
	if down.Key != "a" || down.Code != "KeyA" || down.Text != "a" || down.UnmodifiedText != "a" {
		t.Fatalf("a: %#v", down)
	}
	if down.WindowsVirtualKeyCode != 65 {
		t.Fatalf("a: windows = %d, want 65", down.WindowsVirtualKeyCode)
	}

	events = encodeKey('A')
	if events[0].Key != "A" || events[0].UnmodifiedText != "a" {
		t.Fatalf("A: %#v", events[0])
	}
	if events[0].Modifiers&input.ModifierShift == 0 {
		t.Fatal("A must carry the shift modifier")
	}

	events = encodeKey('5')
	if events[0].Key != "5" || events[0].Code != "Digit5" || events[0].Text != "5" {
		t.Fatalf("5: %#v", events[0])
	}

	events = encodeKey(' ')
	if events[0].Key != " " || events[0].Code != "Space" || events[0].Text != " " {
		t.Fatalf("space: %#v", events[0])
	}

	events = encodeKey(';')
	if events[0].Code != "Semicolon" || events[0].Text != ";" {
		t.Fatalf("semicolon: %#v", events[0])
	}
}

func TestEncodeKeyUnicode(t *testing.T) {
	for _, r := range []rune{'\u00e9', '\u4e2d', '\U0001f642'} {
		events := encodeKey(r)
		if len(events) != 2 {
			t.Fatalf("%#U: events = %d, want 2", r, len(events))
		}
		down := events[0]
		if down.Key != string(r) || down.Text != string(r) || down.UnmodifiedText != string(r) {
			t.Fatalf("%#U: %#v", r, down)
		}
		if events[1].Key != string(r) || events[1].Type != input.KeyUp {
			t.Fatalf("%#U keyup: %#v", r, events[1])
		}
	}
}

func TestEncodeKeyNewlineBecomesEnter(t *testing.T) {
	events := encodeKey('\n')
	if events[0].Key != "Enter" {
		t.Fatalf("\\n must encode as Enter, got %q", events[0].Key)
	}
}
