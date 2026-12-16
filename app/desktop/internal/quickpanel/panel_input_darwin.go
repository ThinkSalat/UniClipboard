package quickpanel

import (
	"unicode/utf16"

	"github.com/ebitengine/purego/objc"
)

func (*macPlatform) TargetForeground(target Target) bool {
	return macTargetForeground(target)
}

func macTargetForeground(target Target) bool {
	pid, born := macIdentity(macFront())
	return pid == target.PID && born == target.Born
}

func (p *macPlatform) ListenPanelKeys(target Target, onKey func(PanelKey)) (func(), error) {
	if !p.TargetForeground(target) {
		return nil, ErrFocus
	}
	if p.secure() {
		return nil, ErrProtected
	}
	return registerKeyIntercept(target, onKey)
}

func (t *macPasteTap) panelKey(event uintptr) bool {
	// The tap runs on its own CFRunLoop, outside AppKit's event pool.
	pool := macSend(objc.ID(objc.GetClass("NSAutoreleasePool")), "new")
	defer macSend(pool, "drain")
	if t.api.secure() || !macTargetForeground(t.target) {
		sendPanelKey(t.pressed, PanelKey{Command: "dismiss"})
		return false
	}
	flags := t.api.getFlags(event)
	if flags&(macFlagControl|macFlagCommand) != 0 {
		return false
	}
	key := PanelKey{Shift: flags&macFlagShift != 0}
	switch t.api.getIntField(event, cgKeyboardEventKeycode) {
	case 36, 76:
		key.Command = "enter"
	case 53:
		key.Command = "escape"
	case 126:
		key.Command = "up"
	case 125:
		key.Command = "down"
	case 123:
		key.Command = "left"
	case 124:
		key.Command = "right"
	case 51:
		key.Command = "backspace"
	default:
		var buf [8]uint16
		var n uintptr
		t.api.getText(event, uintptr(len(buf)), &n, &buf[0])
		if n == 0 || n > uintptr(len(buf)) || buf[0] < 32 || buf[0] >= 0xf700 && buf[0] <= 0xf8ff {
			return false
		}
		key.Text = string(utf16.Decode(buf[:n]))
	}
	sendPanelKey(t.pressed, key)
	return true
}
