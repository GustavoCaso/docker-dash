package ui

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"charm.land/bubbles/v2/key"
	tea "charm.land/bubbletea/v2"

	"github.com/charmbracelet/x/exp/teatest/v2"
	zone "github.com/lrstanley/bubblezone/v2"

	"github.com/GustavoCaso/docker-dash/internal/client"
	"github.com/GustavoCaso/docker-dash/internal/config"
	"github.com/GustavoCaso/docker-dash/internal/ui/components/header"
	"github.com/GustavoCaso/docker-dash/internal/ui/message"
	"github.com/GustavoCaso/docker-dash/internal/ui/sections"
)

// Images.
func TestImageListRendersItems(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "nginx")
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestImageListLayersVisible(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "No layer information available")
	// We fetch the layers of the second image
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	waitForString(t, tm, "ADD file:eb15dbd6")
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestImagePruneCommand(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "<none>:<none>") // dangling image
	tm.Send(tea.KeyPressMsg{Code: 'P', Text: "P"})
	time.Sleep(500 * time.Millisecond)
	tm.Send(tea.KeyPressMsg{Code: 'y', Text: "y"}) // confirm prune command

	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return !strings.Contains(s, "<none>:<none>")
	})
	waitForString(t, tm, "nginx") // used images remain
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestImageUpdateInterval(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{
		UpdateCheck: config.UpdateCheckConfig{
			Enabled:  true,
			Interval: "1s",
		},
	}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "nginx:latest") // image with update
	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return !strings.Contains(s, "⬆")
	})
	time.Sleep(1 * time.Second)

	waitForString(t, tm, "⬆")
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

// Containers.
func TestContainerListLogsPanel(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")
	// Navigate header right to switch to Containers view (default is Images)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})

	// Wait for Containers view to render
	waitForString(t, tm, "nginx-proxy")
	// Set focus on panels
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	// Navigate to logs panel using shift+right
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})

	waitForString(t, tm, "Starting application")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestExecPanel(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	// Wait for initial render
	waitForString(t, tm, "Images")

	// Navigate header right to switch to Containers view (default is Images)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})

	// Wait for Containers view to render
	waitForString(t, tm, "nginx-proxy")

	// Navigate to first container (should be running)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	// Set focus on panels
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	// Navigate to exec panel using shift+right (panels: details=0, logs=1, stats=2, filetree=3, exec=4)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})

	// Wait for the mock shell prompt and the status bar hint on how to leave
	// the terminal. Checked together: each wait consumes the output stream.
	waitFor(t, tm, func(b []byte) bool {
		out := string(b)
		return strings.Contains(out, "$ ") && strings.Contains(out, "exit terminal")
	})

	// While the terminal captures input, keys go to the shell.
	for _, r := range "qx" {
		tm.Send(tea.KeyPressMsg{Code: r, Text: string(r)})
	}
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEnter})
	waitForString(t, tm, "mock output for: qx")

	// ctrl+c is the quit binding, but inside the terminal it must reach the
	// shell instead (the mock shell echoes it as ^C) and the app keeps running.
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl})
	waitForString(t, tm, "^C")

	// Release the terminal, then quit works again.
	tm.Send(tea.KeyPressMsg{Code: ']', Mod: tea.ModCtrl})
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestContainerListDetailsVisible(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	// Wait for initial render
	waitForString(t, tm, "Images")
	// Navigate header right to switch to Containers view (default is Images)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	// Select a container - details panel is always shown (it's the default panel)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	waitForString(t, tm, "Container:")
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestContainerListStatsShowsLabels(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")

	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	waitForString(t, tm, "nginx-proxy")
	// Set focus on panels
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	// Navigate to stats panel (index 2: details=0, logs=1, stats=2)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	// Both labels appear in the same rendered frame; check them together so the
	// ANSI compressor (which only diffs changed lines) doesn't swallow one of them.
	teatest.WaitFor(t, tm.Output(), func(b []byte) bool {
		s := string(b)
		return strings.Contains(s, "NET") && strings.Contains(s, "I/O")
	}, teatest.WithCheckInterval(time.Millisecond*100), teatest.WithDuration(time.Second*3))
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestSwitchingSectionResetActiveView(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")
	// Switch section and back
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	waitForString(t, tm, "old-container")
	tm.Send(tea.KeyPressMsg{Code: tea.KeyLeft})
	waitFor(t, tm, func(b []byte) bool {
		return !strings.Contains(string(b), "old-container")
	})
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestContainerListPrune(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")

	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})

	waitForString(t, tm, "old-container") // stopped container present initially
	tm.Send(tea.KeyPressMsg{Code: 'P', Text: "P"})
	time.Sleep(500 * time.Millisecond)
	tm.Send(tea.KeyPressMsg{Code: 'y', Text: "y"}) // confirm prune command

	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return !strings.Contains(s, "old-container")
	})
	waitForString(t, tm, "nginx-proxy") // running containers remain
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestContainerListRestartConfirmationModal(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")

	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	waitForString(t, tm, "nginx-proxy")

	tm.Send(tea.KeyPressMsg{Code: 'R', Text: "R"})
	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return strings.Contains(s, "Restart Container") && strings.Contains(s, "[y] confirm")
	})

	// Dismiss without confirming — banner text from a reload cycle is unreliable.
	tm.Send(tea.KeyPressMsg{Code: 'n', Text: "n"})
	waitForString(t, tm, "nginx-proxy")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestContainerFilesPanelShowsEntries(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")

	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	waitForString(t, tm, "nginx-proxy")

	// Set focus on panels then navigate to files panel (details=0, logs=1, stats=2, files=3)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyTab})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})

	// Wait for both directory and file entries to appear together
	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return strings.Contains(s, "etc") && strings.Contains(s, "nginx.conf")
	})

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

// Volumes.
func TestVolumesView(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	// Wait for initial render
	waitForString(t, tm, "Images")

	// Navigate header right twice to switch to Volumes view
	// (Images -> Containers -> Volumes)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})

	// Wait for Volumes view to render
	waitForString(t, tm, "postgres_data")

	// Quit
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

// Networks.
func TestSwitchingSectionSetNetworksActiveView(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")
	// Navigate to Networks view (Images -> Containers -> Volumes -> Networks)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return strings.Contains(s, "bridge") && strings.Contains(s, "abc123def456")
	})
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestNetworkListDelete(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")
	// Navigate to Networks view (Images -> Containers -> Volumes -> Networks)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	// Delete the selected network (bridge)
	tm.Send(tea.KeyPressMsg{Code: 'D', Text: "D"})
	// Modal title and hint both appear in the same render; check for both in one pass
	// to avoid consuming the output reader between two separate waitForString calls.
	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return strings.Contains(s, "Delete Network") && strings.Contains(s, "[y] confirm")
	})
	tm.Send(tea.KeyPressMsg{Code: 'y', Text: "y"}) // confirm delete command
	time.Sleep(500 * time.Millisecond)
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

// Volumes.
func TestVolumeListDelete(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")

	// Navigate to Volumes view (Images -> Containers -> Volumes)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})

	waitForString(t, tm, "postgres_data")

	// Navigate to app_data (unused, index 3)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyDown})

	// Press 'd' to delete
	tm.Send(tea.KeyPressMsg{Code: 'd', Text: "d"})
	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return strings.Contains(s, "Delete Volume") && strings.Contains(s, "[y] confirm")
	})
	tm.Send(tea.KeyPressMsg{Code: 'y', Text: "y"})
	waitForString(t, tm, "deleted")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestVolumePruneCommand(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")

	// Navigate to Volumes view
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})

	waitForString(t, tm, "app_data") // unused volume present initially
	tm.Send(tea.KeyPressMsg{Code: 'P', Text: "P"})
	time.Sleep(500 * time.Millisecond)
	tm.Send(tea.KeyPressMsg{Code: 'y', Text: "y"}) // confirm prune

	waitFor(t, tm, func(b []byte) bool {
		return !strings.Contains(string(b), "app_data")
	})
	waitForString(t, tm, "postgres_data") // in-use volumes remain

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

// Compose.
func TestComposeSectionVisible(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))
	waitForString(t, tm, "Images")

	// Navigate to Compose view (Images -> Containers -> Volumes -> Networks -> Compose)
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})
	tm.Send(tea.KeyPressMsg{Code: tea.KeyRight})

	waitForString(t, tm, "web-app")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestAutoRefreshInvalidInterval(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	cfg := &config.Config{
		Refresh: config.RefreshConfig{Interval: "not-a-duration"},
	}
	m := New(context.Background(), "test", cfg, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	// Invalid interval should surface as an error banner
	waitForString(t, tm, "Invalid refresh interval")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestAutoRefreshValidInterval(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	cfg := &config.Config{
		Refresh: config.RefreshConfig{Interval: "500ms"},
	}
	m := New(context.Background(), "test", cfg, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	// UI should still render normally with a valid interval configured
	waitForString(t, tm, "Images")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestConfirmationModalAppearsOnDelete(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	// Default view is Images — wait for it
	waitForString(t, tm, "nginx")

	// Press 'd' to trigger delete — modal should appear
	tm.Send(tea.KeyPressMsg{Code: 'd', Text: "d"})

	// Modal title and hint both appear in the same render; check for both in one pass
	// to avoid consuming the output reader between two separate waitForString calls.
	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return strings.Contains(s, "Delete Image") && strings.Contains(s, "[y] confirm")
	})

	// Dismiss the modal before quitting — 'q' is swallowed by the modal.
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestConfirmationModalDismissedOnN(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	waitForString(t, tm, "nginx")

	// Trigger delete modal
	tm.Send(tea.KeyPressMsg{Code: 'd', Text: "d"})
	waitForString(t, tm, "Delete Image")

	// Press 'n' to cancel — modal should disappear, images list should be visible again
	tm.Send(tea.KeyPressMsg{Code: 'n', Text: "n"})
	waitForString(t, tm, "nginx")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestConfirmationModalDismissedOnEsc(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	waitForString(t, tm, "nginx")

	// Trigger delete modal
	tm.Send(tea.KeyPressMsg{Code: 'd', Text: "d"})
	waitForString(t, tm, "Delete Image")

	// Press 'esc' to cancel
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	waitForString(t, tm, "nginx")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestConfirmationModalConfirmDeletesImage(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	waitForString(t, tm, "nginx")

	// Press 'd' to trigger delete on the first image (nginx:latest)
	tm.Send(tea.KeyPressMsg{Code: 'd', Text: "d"})
	waitForString(t, tm, "Delete Image")

	// Confirm with 'y' — banner should show success
	tm.Send(tea.KeyPressMsg{Code: 'y', Text: "y"})
	waitForString(t, tm, "deleted")

	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestContextualKeyBindingsBeforeViewRender(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)

	// Send AddContextualKeyBindingsMsg before activeKeys is set — must not panic.
	m.Update(message.AddContextualKeyBindingsMsg{
		Bindings: []key.Binding{key.NewBinding(key.WithKeys("x"))},
	})

	// Send ClearContextualKeyBindingsMsg before activeKeys is set — must not panic.
	m.Update(message.ClearContextualKeyBindingsMsg{})
}

func TestSpinnerOverlayFollowsShowAndCancelMessages(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	appModel, ok := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager).(*model)
	if !ok {
		t.Fatal("New should return *model")
	}

	appModel.Update(tea.WindowSizeMsg{Width: 300, Height: 100})
	appModel.Update(message.ShowSpinnerMsg{
		ID:   "images",
		Text: "Refreshing...",
		Scope: message.SpinnerScope{
			Section: string(sections.ImagesSection),
		},
	})

	if !strings.Contains(appModel.View().Content, "Refreshing...") {
		t.Fatal("spinner overlay should render after ShowSpinnerMsg")
	}

	appModel.Update(message.CancelSpinnerMsg{ID: "images"})

	if strings.Contains(appModel.View().Content, "Refreshing...") {
		t.Fatal("spinner overlay should disappear after CancelSpinnerMsg")
	}
}

func TestSpinnerOverlayHidesWhenActiveSectionHasNoSpinner(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	appModel, ok := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager).(*model)
	if !ok {
		t.Fatal("New should return *model")
	}

	appModel.Update(tea.WindowSizeMsg{Width: 300, Height: 100})
	appModel.Update(message.ShowSpinnerMsg{
		ID:   "images",
		Text: "Refreshing...",
		Scope: message.SpinnerScope{
			Section: string(sections.ImagesSection),
		},
	})
	appModel.Update(message.ShowSpinnerMsg{
		ID:   "containers",
		Text: "Loading containers...",
		Scope: message.SpinnerScope{
			Section: string(sections.ContainersSection),
		},
	})
	appModel.Update(message.CancelSpinnerMsg{ID: "images"})

	if text := appModel.activeSpinnerText(); text != "" {
		t.Fatalf("activeSpinnerText() = %q, want empty string", text)
	}
}

func TestSpinnerOverlayIgnoresNestedActiveSpinner(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	appModel, ok := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager).(*model)
	if !ok {
		t.Fatal("New should return *model")
	}

	appModel.Update(tea.WindowSizeMsg{Width: 300, Height: 100})
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	appModel.Update(message.ShowSpinnerMsg{
		ID:   "containers.files.1",
		Text: "Loading files...",
		Scope: message.SpinnerScope{
			Section: string(sections.ContainersSection),
			Panel:   "Files",
		},
	})

	if text := appModel.activeSpinnerText(); text != "" {
		t.Fatalf("activeSpinnerText() = %q, want empty string", text)
	}
}

func TestSpinnerOverlayShowsNestedSpinnerForActivePanel(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	appModel, ok := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager).(*model)
	if !ok {
		t.Fatal("New should return *model")
	}

	appModel.Update(tea.WindowSizeMsg{Width: 300, Height: 100})
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	// Set focus on panels
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift})
	appModel.Update(message.ShowSpinnerMsg{
		ID:   "containers.files.1",
		Text: "Loading files...",
		Scope: message.SpinnerScope{
			Section: string(sections.ContainersSection),
			Panel:   "Files",
		},
	})

	if text := appModel.activeSpinnerText(); text != "Loading files..." {
		t.Fatalf("activeSpinnerText() = %q, want %q", text, "Loading files...")
	}
}

func TestFilterModeBlocksGlobalShortcuts(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager)
	tm := teatest.NewTestModel(t, m, teatest.WithInitialTermSize(300, 100))

	// Default view is Images — wait for it
	waitForString(t, tm, "nginx")

	// Activate filter mode with '/'
	tm.Send(tea.KeyPressMsg{Code: '/', Text: "/"})

	// 'd' would normally open the delete confirmation modal; in filter mode it
	// should be treated as filter input, so no confirmation modal must appear.
	tm.Send(tea.KeyPressMsg{Code: 'd', Text: "d"})

	waitFor(t, tm, func(b []byte) bool {
		s := string(b)
		return !strings.Contains(s, "Delete Image")
	})

	// Exit filter mode with Esc, then quit normally.
	tm.Send(tea.KeyPressMsg{Code: tea.KeyEscape})
	tm.Send(tea.KeyPressMsg{Code: 'c', Mod: tea.ModCtrl, Text: "ctrl+c"})
	tm.WaitFinished(t, teatest.WithFinalTimeout(time.Second))
}

func TestContextualKeyBindingsProcessedDuringFilterMode(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	appModel, ok := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager).(*model)
	if !ok {
		t.Fatal("New should return *model")
	}

	// activeKeys is set lazily inside View(); trigger it.
	appModel.Update(tea.WindowSizeMsg{Width: 300, Height: 100})
	appModel.View()

	// Activate filter on the active section.
	appModel.Update(tea.KeyPressMsg{Code: '/', Text: "/"})

	if !appModel.isFilterActive() {
		t.Fatal("filter mode did not activate")
	}

	if appModel.activeKeys == nil {
		t.Fatal("activeKeys should not be nil after View()")
	}

	sentinel := key.NewBinding(key.WithKeys("x"), key.WithHelp("x", "sentinel"))

	// AddContextualKeyBindingsMsg must be processed even while filter is active.
	appModel.Update(message.AddContextualKeyBindingsMsg{Bindings: []key.Binding{sentinel}})

	shortHelp := appModel.activeKeys.ShortHelp()
	found := false
	for _, b := range shortHelp {
		if slices.Contains(b.Keys(), "x") {
			found = true
			break
		}
	}
	if !found {
		t.Error("contextual binding should appear in ShortHelp after AddContextualKeyBindingsMsg during filter mode")
	}

	// ClearContextualKeyBindingsMsg must also be processed while filter is active.
	appModel.Update(message.ClearContextualKeyBindingsMsg{})

	shortHelp = appModel.activeKeys.ShortHelp()
	for _, b := range shortHelp {
		if slices.Contains(b.Keys(), "x") {
			t.Error(
				"contextual binding should be gone from ShortHelp after ClearContextualKeyBindingsMsg during filter mode",
			)
			break
		}
	}
}

func TestArrowKeysStayInContainersWhenLogsPanelFocused(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	appModel, ok := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager).(*model)
	if !ok {
		t.Fatal("New should return *model")
	}

	appModel.Update(tea.WindowSizeMsg{Width: 300, Height: 100})
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyRight}) // Images -> Containers
	// Set focus on panels
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyTab})
	appModel.Update(tea.KeyPressMsg{Code: tea.KeyRight, Mod: tea.ModShift}) // Details -> Logs panel

	section := appModel.activeSection()
	if section.ActivePanelName() != "Logs" {
		t.Fatalf("active panel = %q, want Logs", section.ActivePanelName())
	}
	if !section.IsPanelFocused() {
		t.Fatal("expected panel focus to be active")
	}

	appModel.Update(tea.KeyPressMsg{Code: tea.KeyRight})
	if appModel.header.ActiveView() != header.ViewContainers {
		t.Fatal("right arrow should not switch header when logs panel is focused")
	}

	appModel.Update(tea.KeyPressMsg{Code: tea.KeyLeft})
	if appModel.header.ActiveView() != header.ViewContainers {
		t.Fatal("left arrow should not switch header when logs panel is focused")
	}
}

// collectStaggerMsgs runs a command tree and returns every staggeredRefreshMsg
// it produces. Tick commands block until their boundary (staggerRefreshDelay),
// so callers pay real time per chain link.
func collectStaggerMsgs(cmd tea.Cmd) []staggeredRefreshMsg {
	if cmd == nil {
		return nil
	}
	switch msg := cmd().(type) {
	case tea.BatchMsg:
		var out []staggeredRefreshMsg
		for _, c := range msg {
			out = append(out, collectStaggerMsgs(c)...)
		}
		return out
	case staggeredRefreshMsg:
		return []staggeredRefreshMsg{msg}
	default:
		return nil
	}
}

func newStaggerTestModel(t *testing.T) *model {
	zoneManager := zone.New()
	defer zoneManager.Close()
	t.Helper()
	appModel, ok := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager).(*model)
	if !ok {
		t.Fatal("New should return *model")
	}
	appModel.Update(tea.WindowSizeMsg{Width: 300, Height: 100})
	return appModel
}

func TestForwardMessageStaggeredStartsNewGeneration(t *testing.T) {
	appModel := newStaggerTestModel(t)

	_, cmd := appModel.forwardMessageStaggered(tea.KeyPressMsg{Code: 'r', Text: "r"})

	if appModel.refreshGeneration != 1 {
		t.Fatalf("refreshGeneration = %d, want 1", appModel.refreshGeneration)
	}

	msgs := collectStaggerMsgs(cmd)
	if len(msgs) != 1 {
		t.Fatalf("got %d staggeredRefreshMsg, want 1", len(msgs))
	}
	tick := msgs[0]
	if tick.generation != 1 {
		t.Errorf("tick generation = %d, want 1", tick.generation)
	}
	wantPending := len(appModel.allSections()) - 1
	if len(tick.pending) != wantPending {
		t.Errorf("pending sections = %d, want %d", len(tick.pending), wantPending)
	}
	active := appModel.activeSection()
	for _, section := range tick.pending {
		if section == active {
			t.Error("active section should not be in pending; it refreshes immediately")
		}
	}
}

func TestStaggeredRefreshChainAdvances(t *testing.T) {
	appModel := newStaggerTestModel(t)

	_, cmd := appModel.forwardMessageStaggered(tea.KeyPressMsg{Code: 'r', Text: "r"})
	msgs := collectStaggerMsgs(cmd)
	if len(msgs) != 1 {
		t.Fatalf("got %d staggeredRefreshMsg, want 1", len(msgs))
	}

	// Feed ticks back into Update until the chain ends; each link must drop
	// exactly one pending section and keep the same generation.
	tick := msgs[0]
	for len(tick.pending) > 1 {
		_, nextCmd := appModel.Update(tick)
		next := collectStaggerMsgs(nextCmd)
		if len(next) != 1 {
			t.Fatalf("with %d pending sections: got %d follow-up ticks, want 1", len(tick.pending), len(next))
		}
		if len(next[0].pending) != len(tick.pending)-1 {
			t.Fatalf("follow-up tick pending = %d, want %d", len(next[0].pending), len(tick.pending)-1)
		}
		if next[0].generation != tick.generation {
			t.Fatalf("follow-up tick generation = %d, want %d", next[0].generation, tick.generation)
		}
		tick = next[0]
	}

	// Last pending section: no further tick scheduled.
	_, lastCmd := appModel.Update(tick)
	if extra := collectStaggerMsgs(lastCmd); len(extra) != 0 {
		t.Fatalf("chain should end after last pending section, got %d extra ticks", len(extra))
	}
}

func TestStaggeredRefreshDropsSupersededChain(t *testing.T) {
	appModel := newStaggerTestModel(t)

	_, firstCmd := appModel.forwardMessageStaggered(tea.KeyPressMsg{Code: 'r', Text: "r"})
	firstTicks := collectStaggerMsgs(firstCmd)
	if len(firstTicks) != 1 {
		t.Fatalf("got %d staggeredRefreshMsg, want 1", len(firstTicks))
	}

	// Second broadcast supersedes the first chain.
	appModel.forwardMessageStaggered(tea.KeyPressMsg{Code: 'r', Text: "r"})
	if appModel.refreshGeneration != 2 {
		t.Fatalf("refreshGeneration = %d, want 2", appModel.refreshGeneration)
	}

	// A tick from the superseded chain must be dropped: no section update, no
	// follow-up tick scheduled.
	_, cmd := appModel.Update(firstTicks[0])
	if cmd != nil {
		t.Fatal("stale-generation tick should produce no command")
	}
}

func waitForString(t *testing.T, tm *teatest.TestModel, s string) {
	t.Helper()
	teatest.WaitFor(
		t,
		tm.Output(),
		func(b []byte) bool {
			return strings.Contains(string(b), s)
		},
		teatest.WithCheckInterval(time.Millisecond*100),
		teatest.WithDuration(time.Second*10),
	)
}

func waitFor(t *testing.T, tm *teatest.TestModel, f func(b []byte) bool) {
	t.Helper()
	teatest.WaitFor(
		t,
		tm.Output(),
		f,
		teatest.WithCheckInterval(time.Millisecond*100),
		teatest.WithDuration(time.Second*10),
	)
}

func TestHeaderClickSwitchesSection(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	m, ok := New(context.Background(), "test", &config.Config{}, client.NewMockClient(), zoneManager).(*model)
	if !ok {
		t.Fatal("New should return *model")
	}
	m.Update(tea.WindowSizeMsg{Width: 300, Height: 100})
	m.View()

	// Zone positions are recorded asynchronously after Scan.
	deadline := time.Now().Add(time.Second)
	composeZone := zoneManager.Get("compose")
	for composeZone.IsZero() && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
		composeZone = zoneManager.Get("compose")
	}
	if composeZone.IsZero() {
		t.Fatal("compose header zone was never recorded")
	}

	m.Update(tea.MouseClickMsg{X: composeZone.StartX, Y: composeZone.StartY, Button: tea.MouseLeft})

	if m.header.ActiveView() != header.ViewCompose {
		t.Errorf("clicking the compose tab should activate it, got %v", m.header.ActiveView())
	}
}
