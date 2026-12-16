package quickpanel

import (
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	keyboardLayout = user32.NewProc("GetKeyboardLayout")
	translateKey   = user32.NewProc("ToUnicodeEx")
	toggleState    = user32.NewProc("GetKeyState")
)

func (*windowsPlatform) TargetForeground(target Target) bool {
	hwnd, _, _ := getForeground.Call()
	return hwnd != 0 && hwnd == target.ID
}

func (p *windowsPlatform) ListenPanelKeys(target Target, onKey func(PanelKey)) (func(), error) {
	if !p.TargetForeground(target) {
		return nil, ErrFocus
	}
	return registerKeyIntercept(target, onKey)
}

func (h *ctrlVHook) panelKey(message uintptr, ev *keyboardHookEvent) bool {
	hwnd, _, _ := getForeground.Call()
	if hwnd != h.target.ID {
		sendPanelKey(h.pressed, PanelKey{Command: "dismiss"})
		return false
	}
	vk := ev.key
	if vk >= 256 {
		return false
	}
	if message == keyUpMessage || message == sysKeyUpMessage {
		consumed := h.swallowed[vk]
		h.swallowed[vk] = false
		return consumed
	}
	if message != keyDownMessage || keyIsDown(windows.VK_CONTROL) || keyIsDown(windows.VK_MENU) ||
		keyIsDown(windows.VK_LWIN) || keyIsDown(windows.VK_RWIN) {
		return false
	}
	key := PanelKey{Shift: keyIsDown(windows.VK_SHIFT)}
	switch vk {
	case windows.VK_RETURN:
		key.Command = "enter"
	case windows.VK_ESCAPE:
		key.Command = "escape"
	case windows.VK_UP:
		key.Command = "up"
	case windows.VK_DOWN:
		key.Command = "down"
	case windows.VK_LEFT:
		key.Command = "left"
	case windows.VK_RIGHT:
		key.Command = "right"
	case windows.VK_BACK:
		key.Command = "backspace"
	default:
		key.Text = panelKeyText(hwnd, ev, key.Shift)
		if key.Text == "" {
			return false
		}
	}
	h.swallowed[vk] = true
	sendPanelKey(h.pressed, key)
	return true
}

func panelKeyText(hwnd uintptr, ev *keyboardHookEvent, shift bool) string {
	thread, _, _ := getWindowPID.Call(hwnd, 0)
	layout, _, _ := keyboardLayout.Call(thread)
	var state [256]byte
	if shift {
		state[windows.VK_SHIFT] = 0x80
	}
	caps, _, _ := toggleState.Call(windows.VK_CAPITAL)
	state[windows.VK_CAPITAL] = byte(caps & 1)
	var buf [8]uint16
	// Bit 2 leaves the foreground application's dead-key state unchanged.
	n, _, _ := translateKey.Call(uintptr(ev.key), uintptr(ev.scanCode), uintptr(unsafe.Pointer(&state[0])),
		uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 4, layout)
	if n == 0 || n > uintptr(len(buf)) || buf[0] < 32 {
		return ""
	}
	return string(utf16.Decode(buf[:n]))
}
