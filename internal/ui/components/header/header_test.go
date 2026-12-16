package header

import (
	"strings"
	"testing"

	zone "github.com/lrstanley/bubblezone/v2"

	"github.com/GustavoCaso/docker-dash/internal/ui/theme"
)

func TestHeaderNewDefaults(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	h := New("test", zoneManager)

	if h.ActiveView() != ViewImages {
		t.Errorf("expected initial ActiveView to be ViewImages, got %v", h.ActiveView())
	}
}

func TestHeaderMoveRight(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	h := New("test", zoneManager)

	if h.ActiveView() != ViewImages {
		t.Fatalf("expected ViewImages at start, got %v", h.ActiveView())
	}

	h.MoveRight()
	if h.ActiveView() != ViewContainers {
		t.Errorf("expected ViewContainers after MoveRight, got %v", h.ActiveView())
	}

	h.MoveRight()
	if h.ActiveView() != ViewVolumes {
		t.Errorf("expected ViewVolumes after second MoveRight, got %v", h.ActiveView())
	}

	h.MoveRight()
	if h.ActiveView() != ViewNetworks {
		t.Errorf("expected ViewNetworks after third MoveRight, got %v", h.ActiveView())
	}

	h.MoveRight()
	if h.ActiveView() != ViewCompose {
		t.Errorf("expected ViewCompose after fourth MoveRight, got %v", h.ActiveView())
	}

	h.MoveRight()
	if h.ActiveView() != ViewImages {
		t.Errorf("expected ViewImages after wrapping MoveRight, got %v", h.ActiveView())
	}
}

func TestHeaderMoveLeft(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	h := New("test", zoneManager)

	h.MoveLeft()
	if h.ActiveView() != ViewCompose {
		t.Errorf("expected ViewCompose after MoveLeft from start, got %v", h.ActiveView())
	}

	h.MoveLeft()
	if h.ActiveView() != ViewNetworks {
		t.Errorf("expected ViewNetworks after second MoveLeft, got %v", h.ActiveView())
	}

	h.MoveLeft()
	if h.ActiveView() != ViewVolumes {
		t.Errorf("expected ViewVolumes after third MoveLeft, got %v", h.ActiveView())
	}

	h.MoveLeft()
	if h.ActiveView() != ViewContainers {
		t.Errorf("expected ViewContainers after fourth MoveLeft, got %v", h.ActiveView())
	}

	h.MoveLeft()
	if h.ActiveView() != ViewImages {
		t.Errorf("expected ViewImages after fifth MoveLeft, got %v", h.ActiveView())
	}
}

func TestHeaderMoveMouse(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	h := New("test", zoneManager)

	if h.ActiveView() != ViewImages {
		t.Fatalf("expected ViewImages at start, got %v", h.ActiveView())
	}

	h.MoveMouse(ComposeIndex)
	if h.ActiveView() != ViewCompose {
		t.Fatalf("expected ViewCompose, got %v", h.ActiveView())
	}

	h.MoveMouse(VolumeIndex)
	if h.ActiveView() != ViewVolumes {
		t.Fatalf("expected ViewVolumes, got %v", h.ActiveView())
	}

	h.MoveMouse(ImageIndex)
	if h.ActiveView() != ViewImages {
		t.Fatalf("expected ViewImages, got %v", h.ActiveView())
	}

	h.MoveMouse(NetworkIndex)
	if h.ActiveView() != ViewNetworks {
		t.Fatalf("expected ViewNetworks, got %v", h.ActiveView())
	}

	h.MoveMouse(ContainerIndex)
	if h.ActiveView() != ViewContainers {
		t.Fatalf("expected ViewContainers, got %v", h.ActiveView())
	}
}

func TestHeaderViewContainsSectionNames(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	h := New("test", zoneManager)
	h.SetWidth(120)

	output := h.View()

	for _, expected := range []string{"Images", "Containers", "Volumes", "Networks", "Compose"} {
		if !strings.Contains(output, expected) {
			t.Errorf("expected View() output to contain %q", expected)
		}
	}
}

func TestHeaderViewContainsDockerIcon(t *testing.T) {
	zoneManager := zone.New()
	defer zoneManager.Close()
	h := New("test", zoneManager)
	h.SetWidth(120)

	output := h.View()

	if !strings.Contains(output, theme.IconDocker) {
		t.Error("expected View() output to contain Docker icon")
	}
}
