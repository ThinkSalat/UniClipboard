package quickpanel

import (
	"slices"
	"testing"
)

type focusTarget struct {
	stubControllerPlatform
	lost  bool
	calls []string
}

func (f *focusTarget) Activate(Target) error {
	f.calls = append(f.calls, "activate")
	return nil
}
func (f *focusTarget) Ready(Target) (bool, error) {
	f.calls = append(f.calls, "ready")
	if f.lost {
		return false, ErrFocus
	}
	return true, nil
}
func (f *focusTarget) Paste(Target) error {
	f.calls = append(f.calls, "paste")
	return nil
}

func TestInactivePanelPaste(t *testing.T) {
	for _, tc := range []struct {
		name, mark string
		lost, sent bool
	}{
		{"original target", "mark-1", false, true},
		{"other window", "mark-1", true, false},
		{"clipboard replaced", "mark-2", false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := &focusTarget{lost: tc.lost}
			f.target = Target{ID: 42}
			c := New(Options{Context: t.Context(), Platform: f, Clipboard: &stubControllerClipboard{}, PreserveFocus: true,
				Visible: func(visible bool) {
					if !visible {
						f.calls = append(f.calls, "hide")
					}
				},
			})
			c.Open()
			c.handleApplied(t.Context(), c.generation, tc.mark, nil, true, false, true)
			want := []string{"hide", "ready"}
			if tc.sent {
				want = append(want, "paste")
			}
			if !slices.Equal(f.calls, want) || c.Sent != tc.sent {
				t.Fatalf("steps %v, sent %v", f.calls, c.Sent)
			}
		})
	}
}

func TestInactivePanelCancel(t *testing.T) {
	f := &focusTarget{}
	f.target = Target{ID: 42}
	f.ownsForeground = true
	c := New(Options{Context: t.Context(), Platform: f, Clipboard: &stubControllerClipboard{}, PreserveFocus: true})
	c.Open()
	generation := c.generation
	c.Dismiss(true)
	c.handleApplied(t.Context(), generation, "mark-1", nil, true, false, true)
	if len(f.calls) != 0 {
		t.Fatalf("stale session: %v", f.calls)
	}
}
