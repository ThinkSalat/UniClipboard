package desktopui

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
)

func TestInactivePanelSearch(t *testing.T) {
	p := &quickPanelState{live: &quickLive{d: &viewState{live: &liveState{}}}}
	p.panelKey(quickpanel.PanelKey{Text: "café"})
	p.panelKey(quickpanel.PanelKey{Command: "backspace"})
	if p.query != "caf" || p.queryEnd != 3 || p.queryDue.IsZero() {
		t.Fatal("text edit did not schedule a search")
	}
	p.panelKey(quickpanel.PanelKey{Command: "escape"})
	if p.query != "" {
		t.Fatal("escape did not clear search")
	}
	p.rows = []qpEntry{{id: "first"}, {id: "second"}}
	p.panelKey(quickpanel.PanelKey{Command: "down"})
	if p.selected != 1 {
		t.Fatal("down did not select the next row")
	}
	p.panelKey(quickpanel.PanelKey{Command: "up"})
	if p.selected != 0 {
		t.Fatal("up did not select the previous row")
	}
}

func TestInactivePanelStopsInputOnce(t *testing.T) {
	stops := 0
	p := quickPanelState{stopKeys: func() { stops++ }}
	p.stopPanelInput()
	p.stopPanelInput()
	if stops != 1 {
		t.Fatalf("input stopped %d times", stops)
	}
}

func TestInactivePanelSelectAndPaste(t *testing.T) {
	for _, input := range []string{"mouse", "keyboard"} {
		t.Run(input, func(t *testing.T) {
			board := &stubQuickPanelClipboard{}
			dispatch := make(chan func(), 1)
			p := &quickPanelState{visible: true, preserveFocus: true, hovered: -1, rows: []qpEntry{{id: "one"}, {id: "two"}}, live: &quickLive{d: &viewState{live: newStaticLiveState()}}}
			p.live.system = quickpanel.New(quickpanel.Options{
				Context: t.Context(), Clipboard: board, PreserveFocus: true,
				Platform: &stubQuickPanelPlatform{target: quickpanel.Target{ID: 1}},
				Visible:  func(v bool) { p.visible = v },
				Dispatch: func(fn func()) { dispatch <- fn },
			})
			p.live.system.Open()
			if input == "mouse" {
				view := ui.NewTester(func() {
					button := ui.ButtonBase().Label("Second result")
					button.Children(func() { ui.Text("Second result") })
					p.bindPanelRow(button, 1, p.rows[1])
				}, 240, 60)
				t.Cleanup(view.Close)
				if err := view.Click("Second result"); err != nil {
					t.Fatal(err)
				}
			} else {
				p.panelKey(quickpanel.PanelKey{Command: "down"})
				p.panelKey(quickpanel.PanelKey{Command: "enter"})
			}
			select {
			case fn := <-dispatch:
				fn()
			case <-time.After(2 * time.Second):
				t.Fatal("missing clipboard completion")
			}
			if id, _ := fixtureClipboardResult(board); id != "two" || p.visible || !p.live.system.Sent {
				t.Fatal("failed to paste second row without panel focus")
			}
		})
	}
}
