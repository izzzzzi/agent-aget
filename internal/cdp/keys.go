package cdp

import (
	"runtime"
	"strconv"
	"strings"
	"unicode"

	"github.com/chromedp/cdproto/input"
)

// DOM key runes for special keys. Non-printable keys use private-use runes so
// they survive the string round-trip through pressKey untouched (the same
// scheme chromedp/kb used).
const (
	keyBackspace  = "\b"
	keyTab        = "\t"
	keyEnter      = "\r"
	keyEscape     = "\u001b"
	keyDelete     = "\u007f"
	keyArrowDown  = "\u0301"
	keyArrowLeft  = "\u0302"
	keyArrowRight = "\u0303"
	keyArrowUp    = "\u0304"
	keyEnd        = "\u0305"
	keyHome       = "\u0306"
	keyPageDown   = "\u0307"
	keyPageUp     = "\u0308"
	keyF1         = "\u0801"
)

// pressKey accepts CLI key names while preserving raw key characters.
func pressKey(key string) string {
	switch strings.ToLower(key) {
	case "enter", "return":
		return keyEnter
	case "tab":
		return keyTab
	case "escape", "esc":
		return keyEscape
	case "arrowdown":
		return keyArrowDown
	case "arrowup":
		return keyArrowUp
	case "arrowleft":
		return keyArrowLeft
	case "arrowright":
		return keyArrowRight
	case "home":
		return keyHome
	case "end":
		return keyEnd
	case "backspace":
		return keyBackspace
	case "delete":
		return keyDelete
	case "space":
		return " "
	case "pageup":
		return keyPageUp
	case "pagedown":
		return keyPageDown
	}
	if len(key) >= 2 && (key[0] == 'F' || key[0] == 'f') {
		if n, err := strconv.Atoi(key[1:]); err == nil && n >= 1 && n <= 24 {
			return string([]rune(keyF1)[0] + rune(n-1))
		}
	}
	return key
}

// keyDef mirrors the CDP key data for a single rune.
type keyDef struct {
	code       string
	key        string
	text       string
	unmodified string
	windows    int64
	shift      bool
}

// keyTable maps runes to their DOM key data. Values match the US keyboard
// layout definitions Chrome itself uses (previously supplied by chromedp/kb).
var keyTable = map[rune]keyDef{
	0x0008: {"Backspace", "Backspace", "", "", 8, false},
	0x0009: {"Tab", "Tab", "", "", 9, false},
	0x000d: {"Enter", "Enter", "\r", "\r", 13, false},
	0x001b: {"Escape", "Escape", "", "", 27, false},
	0x0020: {"Space", " ", " ", " ", 32, false},
	0x0021: {"Digit1", "!", "!", "1", 49, true},
	0x0022: {"Quote", "\"", "\"", "'", 222, true},
	0x0023: {"Digit3", "#", "#", "3", 51, true},
	0x0024: {"Digit4", "$", "$", "4", 52, true},
	0x0025: {"Digit5", "%", "%", "5", 53, true},
	0x0026: {"Digit7", "&", "&", "7", 55, true},
	0x0027: {"Quote", "'", "'", "'", 222, false},
	0x0028: {"Digit9", "(", "(", "9", 57, true},
	0x0029: {"Digit0", ")", ")", "0", 48, true},
	0x002a: {"Digit8", "*", "*", "8", 56, true},
	0x002b: {"Equal", "+", "+", "=", 187, true},
	0x002c: {"Comma", ",", ",", ",", 188, false},
	0x002d: {"Minus", "-", "-", "-", 189, false},
	0x002e: {"Period", ".", ".", ".", 190, false},
	0x002f: {"Slash", "/", "/", "/", 191, false},
	0x0030: {"Digit0", "0", "0", "0", 48, false},
	0x0031: {"Digit1", "1", "1", "1", 49, false},
	0x0032: {"Digit2", "2", "2", "2", 50, false},
	0x0033: {"Digit3", "3", "3", "3", 51, false},
	0x0034: {"Digit4", "4", "4", "4", 52, false},
	0x0035: {"Digit5", "5", "5", "5", 53, false},
	0x0036: {"Digit6", "6", "6", "6", 54, false},
	0x0037: {"Digit7", "7", "7", "7", 55, false},
	0x0038: {"Digit8", "8", "8", "8", 56, false},
	0x0039: {"Digit9", "9", "9", "9", 57, false},
	0x003a: {"Semicolon", ":", ":", ";", 186, true},
	0x003b: {"Semicolon", ";", ";", ";", 186, false},
	0x003c: {"Comma", "<", "<", ",", 188, true},
	0x003d: {"Equal", "=", "=", "=", 187, false},
	0x003e: {"Period", ">", ">", ".", 190, true},
	0x003f: {"Slash", "?", "?", "/", 191, true},
	0x0040: {"Digit2", "@", "@", "2", 50, true},
	0x0041: {"KeyA", "A", "A", "a", 65, true},
	0x0042: {"KeyB", "B", "B", "b", 66, true},
	0x0043: {"KeyC", "C", "C", "c", 67, true},
	0x0044: {"KeyD", "D", "D", "d", 68, true},
	0x0045: {"KeyE", "E", "E", "e", 69, true},
	0x0046: {"KeyF", "F", "F", "f", 70, true},
	0x0047: {"KeyG", "G", "G", "g", 71, true},
	0x0048: {"KeyH", "H", "H", "h", 72, true},
	0x0049: {"KeyI", "I", "I", "i", 73, true},
	0x004a: {"KeyJ", "J", "J", "j", 74, true},
	0x004b: {"KeyK", "K", "K", "k", 75, true},
	0x004c: {"KeyL", "L", "L", "l", 76, true},
	0x004d: {"KeyM", "M", "M", "m", 77, true},
	0x004e: {"KeyN", "N", "N", "n", 78, true},
	0x004f: {"KeyO", "O", "O", "o", 79, true},
	0x0050: {"KeyP", "P", "P", "p", 80, true},
	0x0051: {"KeyQ", "Q", "Q", "q", 81, true},
	0x0052: {"KeyR", "R", "R", "r", 82, true},
	0x0053: {"KeyS", "S", "S", "s", 83, true},
	0x0054: {"KeyT", "T", "T", "t", 84, true},
	0x0055: {"KeyU", "U", "U", "u", 85, true},
	0x0056: {"KeyV", "V", "V", "v", 86, true},
	0x0057: {"KeyW", "W", "W", "w", 87, true},
	0x0058: {"KeyX", "X", "X", "x", 88, true},
	0x0059: {"KeyY", "Y", "Y", "y", 89, true},
	0x005a: {"KeyZ", "Z", "Z", "z", 90, true},
	0x005b: {"BracketLeft", "[", "[", "[", 219, false},
	0x005c: {"Backslash", "\\", "\\", "\\", 220, false},
	0x005d: {"BracketRight", "]", "]", "]", 221, false},
	0x005e: {"Digit6", "^", "^", "6", 54, true},
	0x005f: {"Minus", "_", "_", "-", 189, true},
	0x0060: {"Backquote", "`", "`", "`", 192, false},
	0x0061: {"KeyA", "a", "a", "a", 65, false},
	0x0062: {"KeyB", "b", "b", "b", 66, false},
	0x0063: {"KeyC", "c", "c", "c", 67, false},
	0x0064: {"KeyD", "d", "d", "d", 68, false},
	0x0065: {"KeyE", "e", "e", "e", 69, false},
	0x0066: {"KeyF", "f", "f", "f", 70, false},
	0x0067: {"KeyG", "g", "g", "g", 71, false},
	0x0068: {"KeyH", "h", "h", "h", 72, false},
	0x0069: {"KeyI", "i", "i", "i", 73, false},
	0x006a: {"KeyJ", "j", "j", "j", 74, false},
	0x006b: {"KeyK", "k", "k", "k", 75, false},
	0x006c: {"KeyL", "l", "l", "l", 76, false},
	0x006d: {"KeyM", "m", "m", "m", 77, false},
	0x006e: {"KeyN", "n", "n", "n", 78, false},
	0x006f: {"KeyO", "o", "o", "o", 79, false},
	0x0070: {"KeyP", "p", "p", "p", 80, false},
	0x0071: {"KeyQ", "q", "q", "q", 81, false},
	0x0072: {"KeyR", "r", "r", "r", 82, false},
	0x0073: {"KeyS", "s", "s", "s", 83, false},
	0x0074: {"KeyT", "t", "t", "t", 84, false},
	0x0075: {"KeyU", "u", "u", "u", 85, false},
	0x0076: {"KeyV", "v", "v", "v", 86, false},
	0x0077: {"KeyW", "w", "w", "w", 87, false},
	0x0078: {"KeyX", "x", "x", "x", 88, false},
	0x0079: {"KeyY", "y", "y", "y", 89, false},
	0x007a: {"KeyZ", "z", "z", "z", 90, false},
	0x007b: {"BracketLeft", "{", "{", "[", 219, true},
	0x007c: {"Backslash", "|", "|", "\\", 220, true},
	0x007d: {"BracketRight", "}", "}", "]", 221, true},
	0x007e: {"Backquote", "~", "~", "`", 192, true},
	0x007f: {"Delete", "Delete", "", "", 46, false},
	0x0301: {"ArrowDown", "ArrowDown", "", "", 40, false},
	0x0302: {"ArrowLeft", "ArrowLeft", "", "", 37, false},
	0x0303: {"ArrowRight", "ArrowRight", "", "", 39, false},
	0x0304: {"ArrowUp", "ArrowUp", "", "", 38, false},
	0x0305: {"End", "End", "", "", 35, false},
	0x0306: {"Home", "Home", "", "", 36, false},
	0x0307: {"PageDown", "PageDown", "", "", 34, false},
	0x0308: {"PageUp", "PageUp", "", "", 33, false},
	0x0801: {"F1", "F1", "", "", 112, false},
	0x0802: {"F2", "F2", "", "", 113, false},
	0x0803: {"F3", "F3", "", "", 114, false},
	0x0804: {"F4", "F4", "", "", 115, false},
	0x0805: {"F5", "F5", "", "", 116, false},
	0x0806: {"F6", "F6", "", "", 117, false},
	0x0807: {"F7", "F7", "", "", 118, false},
	0x0808: {"F8", "F8", "", "", 119, false},
	0x0809: {"F9", "F9", "", "", 120, false},
	0x080a: {"F10", "F10", "", "", 121, false},
	0x080b: {"F11", "F11", "", "", 122, false},
	0x080c: {"F12", "F12", "", "", 123, false},
	0x080d: {"F13", "F13", "", "", 124, false},
	0x080e: {"F14", "F14", "", "", 125, false},
	0x080f: {"F15", "F15", "", "", 126, false},
	0x0810: {"F16", "F16", "", "", 127, false},
	0x0811: {"F17", "F17", "", "", 128, false},
	0x0812: {"F18", "F18", "", "", 129, false},
	0x0813: {"F19", "F19", "", "", 130, false},
	0x0814: {"F20", "F20", "", "", 131, false},
	0x0815: {"F21", "F21", "", "", 132, false},
	0x0816: {"F22", "F22", "", "", 133, false},
	0x0817: {"F23", "F23", "", "", 134, false},
	0x0818: {"F24", "F24", "", "", 135, false},
}

// encodeKey encodes a keyDown/keyUp sequence for the specified rune. Printable
// characters carry Text and UnmodifiedText on the keyDown event so Chromium
// inserts the text; special keys match their exact CDP definitions.
func encodeKey(r rune) []*input.DispatchKeyEventParams {
	// force \n -> \r so newlines press Enter
	if r == '\n' {
		r = '\r'
	}
	if def, ok := keyTable[r]; ok {
		return encodeKeyDef(r, def)
	}
	if unicode.IsPrint(r) {
		down := input.DispatchKeyEventParams{
			Type:           input.KeyDown,
			Key:            string(r),
			Text:           string(r),
			UnmodifiedText: string(r),
		}
		up := input.DispatchKeyEventParams{
			Type: input.KeyUp,
			Key:  string(r),
		}
		return []*input.DispatchKeyEventParams{&down, &up}
	}
	down := input.DispatchKeyEventParams{Type: input.KeyDown, Key: "Unidentified"}
	up := input.DispatchKeyEventParams{Type: input.KeyUp, Key: "Unidentified"}
	return []*input.DispatchKeyEventParams{&down, &up}
}

func encodeKeyDef(r rune, def keyDef) []*input.DispatchKeyEventParams {
	native := def.windows
	if runtime.GOOS == "darwin" {
		// Chrome on macOS misbehaves when a native virtual key code is sent
		// for these events; the same zeroing chromedp applied.
		native = 0
	}
	down := input.DispatchKeyEventParams{
		Type:                  input.KeyDown,
		Key:                   def.key,
		Code:                  def.code,
		NativeVirtualKeyCode:  native,
		WindowsVirtualKeyCode: def.windows,
	}
	if def.shift {
		down.Modifiers |= input.ModifierShift
	}
	if def.text != "" {
		down.Text = def.text
		down.UnmodifiedText = def.unmodified
	}
	up := input.DispatchKeyEventParams{
		Type:                  input.KeyUp,
		Key:                   def.key,
		Code:                  def.code,
		NativeVirtualKeyCode:  native,
		WindowsVirtualKeyCode: def.windows,
	}
	if def.shift {
		up.Modifiers |= input.ModifierShift
	}
	return []*input.DispatchKeyEventParams{&down, &up}
}
