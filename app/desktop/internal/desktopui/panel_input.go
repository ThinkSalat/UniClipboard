package desktopui

import (
	"unicode/utf8"

	"github.com/egoist/mygo"

	"github.com/uniclipboard/unic/app/desktop/internal/quickpanel"
)

func (p *ProcessPanel) showWindow() {
	q := p.state
	if !q.preserveFocus {
		p.window.Show()
		p.window.Focus()
		return
	}
	p.window.ShowInactive()
	if q.stopKeys != nil || !p.Visible() {
		return
	}
	input, target := p.native.input, p.native.target
	stop, err := input.ListenPanelKeys(target, func(key quickpanel.PanelKey) {
		mygo.RunOnMain(func() {
			if p.state != q || q.stopKeys == nil || !p.Visible() {
				return
			}
			if key.Command == "dismiss" || !input.TargetForeground(target) {
				q.dismissBlur()
				return
			}
			q.panelKey(key)
		})
	})
	if err != nil {
		q.dismissBlur()
		return
	}
	q.stopKeys = stop
	q.postPanelUpdate()
}

func (p *quickPanelState) stopPanelInput() {
	if p.stopKeys != nil {
		p.stopKeys()
		p.stopKeys = nil
	}
}

// The panel never owns a native text editor in this mode. Feed only search
// edits and selection commands into the same model as the focused panel.
func (p *quickPanelState) panelKey(key quickpanel.PanelKey) {
	switch key.Command {
	case "escape":
		p.escape()
	case "up", "down":
		p.navigate(key.Command == "down")
	case "left", "right":
		p.stepPanelImageColumn(key.Command == "right")
	case "enter":
		p.activatePanelSelection(key.Shift, false)
	case "backspace", "":
		if p.menu != "" {
			return
		}
		if key.Command == "backspace" {
			_, size := utf8.DecodeLastRuneInString(p.query)
			p.query = p.query[:len(p.query)-size]
		} else {
			p.query += key.Text
		}
		p.queryStart = utf8.RuneCountInString(p.query)
		p.queryEnd = p.queryStart
		p.queryChanged()
	}
}
