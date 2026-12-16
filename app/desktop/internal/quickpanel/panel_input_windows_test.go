package quickpanel

import (
	"testing"

	"golang.org/x/sys/windows"
)

// Exercise the real layout translation without registering a hook, typing
// into a native app or inspecting clipboard data.
func TestInactivePanelKeyText(t *testing.T) {
	if text := panelKeyText(0, &keyboardHookEvent{key: windows.VK_SPACE}, false); text != " " {
		t.Fatalf("space translated to %q", text)
	}
	if text := panelKeyText(0, &keyboardHookEvent{key: windows.VK_TAB}, false); text != "" {
		t.Fatal("tab treated as printable search text")
	}
}

func BenchmarkInactivePanelText(b *testing.B) {
	ev := keyboardHookEvent{key: windows.VK_SPACE}
	for b.Loop() {
		panelKeyText(0, &ev, false)
	}
}
