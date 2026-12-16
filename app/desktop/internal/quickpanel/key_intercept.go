//go:build darwin || windows

package quickpanel

import "sync/atomic"

// RegisterPasteIntercept is used by Floating Stack in a separate process.
// Keep its single pending paste, while allowing ordered search input in the panel.
func RegisterPasteIntercept(onPaste func()) (func(), error) {
	return registerKeyIntercept(Target{}, func(PanelKey) {
		if onPaste != nil {
			onPaste()
		}
	})
}

func keyBuffer(target Target) chan PanelKey {
	if target.ID == 0 {
		return make(chan PanelKey, 1)
	}
	return make(chan PanelKey, 64)
}

func dispatchKeys(keys <-chan PanelKey, done <-chan struct{}, stopping *atomic.Bool, onKey func(PanelKey)) {
	for {
		select {
		case <-done:
			return
		case key := <-keys:
			if stopping.Load() {
				return
			}
			onKey(key)
		}
	}
}

// The native callback must never wait for the UI thread, including on hide.
// If the UI falls behind, cancel instead of applying an incomplete query.
func sendPanelKey(keys chan PanelKey, key PanelKey) {
	if len(keys) >= cap(keys)-1 {
		key = PanelKey{Command: "dismiss"}
	}
	select {
	case keys <- key:
	default:
	}
}
