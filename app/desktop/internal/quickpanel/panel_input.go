package quickpanel

// PanelInput is available only on hosts that can route search keys without
// making the panel the keyboard window. The caller owns one visible session.
type PanelInput interface {
	ListenPanelKeys(Target, func(PanelKey)) (stop func(), err error)
	TargetForeground(Target) bool
}

type PanelKey struct {
	Command string
	Text    string
	Shift   bool
}
