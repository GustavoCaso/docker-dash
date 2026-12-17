package header

import (
	"charm.land/lipgloss/v2"

	zone "github.com/lrstanley/bubblezone/v2"

	"github.com/GustavoCaso/docker-dash/internal/ui/theme"
)

// View represents the different views available in the header.
type View int

const (
	ViewContainers View = iota
	ViewImages
	ViewVolumes
	ViewNetworks
	ViewCompose
)

// SectionIndex represents the indexes of every Section.
type SectionIndex int

const (
	ImageIndex SectionIndex = iota
	ContainerIndex
	VolumeIndex
	NetworkIndex
	ComposeIndex
)

func (v View) String() string {
	switch v {
	case ViewContainers:
		return "Containers"
	case ViewImages:
		return "Images"
	case ViewVolumes:
		return "Volumes"
	case ViewNetworks:
		return "Networks"
	case ViewCompose:
		return "Compose"
	default:
		return "Unknown"
	}
}

type headerItem struct {
	id    string
	icon  string
	label string
	view  View
}

// Header represents the top navigation tab bar component.
type Header struct {
	zoneManager *zone.Manager
	logo        string
	items       []headerItem
	activeIndex int
	width       int
}

var Tabs = []struct {
		ID  string
		Idx SectionIndex
	}{
		{"images", ImageIndex},
		{"containers", ContainerIndex},
		{"volumes", VolumeIndex},
		{"networks", NetworkIndex},
		{"compose", ComposeIndex},
	}

// New creates a new header with all sections.
func New(version string, zoneManager *zone.Manager) *Header {
	return &Header{
		logo: theme.IconDocker + "  Docker Dash " + version,
		items: []headerItem{
			{id: "images", icon: theme.IconImage, label: "Images", view: ViewImages},
			{id: "containers", icon: theme.IconContainer, label: "Containers", view: ViewContainers},
			{id: "volumes", icon: theme.IconVolume, label: "Volumes", view: ViewVolumes},
			{id: "networks", icon: theme.IconNetwork, label: "Networks", view: ViewNetworks},
			{id: "compose", icon: theme.IconCompose, label: "Compose", view: ViewCompose},
		},
		zoneManager: zoneManager,
		activeIndex: 0,
	}
}

// SetWidth sets the total available width for the header.
func (h *Header) SetWidth(width int) {
	h.width = width
}

// ActiveView returns the currently selected view.
func (h *Header) ActiveView() View {
	if h.activeIndex >= 0 && h.activeIndex < len(h.items) {
		return h.items[h.activeIndex].view
	}
	return ViewImages
}

// MoveMouse navigates to the selected section with the mouse.
func (h *Header) MoveMouse(idx SectionIndex) {
	h.activeIndex = int(idx)
}

// MoveLeft navigates to the previous section, wrapping around.
func (h *Header) MoveLeft() {
	h.activeIndex--
	if h.activeIndex < 0 {
		h.activeIndex = len(h.items) - 1
	}
}

// MoveRight navigates to the next section, wrapping around.
func (h *Header) MoveRight() {
	h.activeIndex++
	if h.activeIndex >= len(h.items) {
		h.activeIndex = 0
	}
}

// View renders the horizontal tab bar with Docker icon pinned to the right.
func (h *Header) View() string {
	var tabParts []string
	sep := theme.HeaderSeparatorStyle.Render("│")

	for i, item := range h.items {
		text := item.icon + " " + item.label
		var rendered string
		if i == h.activeIndex {
			rendered = theme.HeaderActiveItemStyle.Render(text)
		} else {
			rendered = theme.HeaderItemStyle.Render(text)
		}
		tabParts = append(tabParts, h.zoneManager.Mark(item.id, rendered))
		if i < len(h.items)-1 {
			tabParts = append(tabParts, sep)
		}
	}

	tabBar := lipgloss.JoinHorizontal(lipgloss.Center, tabParts...)
	logo := theme.HeaderDockerStyle.Render(h.logo)

	tabBarWidth := lipgloss.Width(tabBar)
	iconWidth := lipgloss.Width(logo)
	spacerWidth := max(h.width-tabBarWidth-iconWidth, 0)
	spacer := lipgloss.NewStyle().Width(spacerWidth).Render("")

	row := lipgloss.JoinHorizontal(lipgloss.Center, tabBar, spacer, logo)
	return theme.HeaderBarStyle.Width(h.width).Render(row)
}
