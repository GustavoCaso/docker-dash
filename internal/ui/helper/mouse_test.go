package helper

import (
	"testing"

	tea "charm.land/bubbletea/v2"
)

func TestOffsetMouseMsgTranslatesCoordinates(t *testing.T) {
	msgs := []tea.MouseMsg{
		tea.MouseClickMsg{X: 10, Y: 5, Button: tea.MouseLeft},
		tea.MouseReleaseMsg{X: 10, Y: 5, Button: tea.MouseLeft},
		tea.MouseWheelMsg{X: 10, Y: 5, Button: tea.MouseWheelDown},
		tea.MouseMotionMsg{X: 10, Y: 5},
	}

	for _, msg := range msgs {
		got, ok := OffsetMouseMsg(msg, 4, 2)
		if !ok {
			t.Fatalf("%T: expected ok", msg)
		}
		if gotType, wantType := typeName(got), typeName(msg); gotType != wantType {
			t.Errorf("type changed: got %s, want %s", gotType, wantType)
		}
		mouse := got.Mouse()
		if mouse.X != 6 || mouse.Y != 3 || mouse.Button != msg.Mouse().Button {
			t.Errorf("%T: unexpected translated mouse %+v", msg, mouse)
		}
	}
}

func TestOffsetMouseMsgRejectsOutOfBounds(t *testing.T) {
	if _, ok := OffsetMouseMsg(tea.MouseWheelMsg{X: 3, Y: 5}, 4, 0); ok {
		t.Error("expected false when X falls left of the origin")
	}
	if _, ok := OffsetMouseMsg(tea.MouseWheelMsg{X: 5, Y: 1}, 0, 2); ok {
		t.Error("expected false when Y falls above the origin")
	}
}

func typeName(msg tea.MouseMsg) string {
	switch msg.(type) {
	case tea.MouseClickMsg:
		return "click"
	case tea.MouseReleaseMsg:
		return "release"
	case tea.MouseWheelMsg:
		return "wheel"
	case tea.MouseMotionMsg:
		return "motion"
	}
	return "unknown"
}
