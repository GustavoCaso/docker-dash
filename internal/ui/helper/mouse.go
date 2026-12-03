package helper

import tea "charm.land/bubbletea/v2"

// OffsetMouseMsg returns msg with dx and dy subtracted from its coordinates,
// so a child component receives positions relative to its own origin.
// It reports false when the translated position falls left of or above the
// origin, or when msg is not a known mouse event type.
func OffsetMouseMsg(msg tea.MouseMsg, dx, dy int) (tea.MouseMsg, bool) {
	mouse := msg.Mouse()
	mouse.X -= dx
	mouse.Y -= dy
	if mouse.X < 0 || mouse.Y < 0 {
		return nil, false
	}

	switch msg.(type) {
	case tea.MouseClickMsg:
		return tea.MouseClickMsg(mouse), true
	case tea.MouseReleaseMsg:
		return tea.MouseReleaseMsg(mouse), true
	case tea.MouseWheelMsg:
		return tea.MouseWheelMsg(mouse), true
	case tea.MouseMotionMsg:
		return tea.MouseMotionMsg(mouse), true
	}
	return nil, false
}
