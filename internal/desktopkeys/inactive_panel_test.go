package desktopkeys

import "testing"

func TestInactivePanelShortcut(t *testing.T) {
	for _, os := range []string{"windows", "darwin", "linux"} {
		found := false
		for _, a := range buildActionsForGOOS(os) {
			if a.ID == ToggleInactivePanel {
				found = true
				if a.Scope != Global || len(Bindings(nil, a)) != 0 {
					t.Fatal("must be opt-in")
				}
				bindings := Bindings(map[string][]string{a.ID: {"ctrl+shift+space"}}, a)
				if len(bindings) != 1 || bindings[0] != "ctrl+shift+space" {
					t.Fatal("custom shortcut lost")
				}
			}
		}
		if found != (os != "linux") {
			t.Fatalf("unexpected support on %s", os)
		}
	}
}
