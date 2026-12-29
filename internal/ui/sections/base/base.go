// Package base provides a reusable Section struct that consolidates the
// bubbles/list setup and filter-mode handling that is otherwise duplicated
// across every section package.
package base

import (
	"fmt"
	"log"
	"strings"
	"time"

	"charm.land/bubbles/v2/key"
	"charm.land/bubbles/v2/list"
	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"
	"github.com/atotto/clipboard"
	"github.com/charmbracelet/x/ansi"

	"github.com/GustavoCaso/docker-dash/internal/ui/helper"
	"github.com/GustavoCaso/docker-dash/internal/ui/keys"
	"github.com/GustavoCaso/docker-dash/internal/ui/message"
	"github.com/GustavoCaso/docker-dash/internal/ui/sections"
	"github.com/GustavoCaso/docker-dash/internal/ui/theme"
)

// Section holds the state that is common to every section: the bubbles list,
// filter-mode tracking, and the current terminal size.
// Embed this struct in each concrete section type and delegate the shared
// behaviour to its methods.
//
// For sections that display a detail panel alongside the list, populate
// Panels and use the panel-aware helpers
// (RemoveItemAndUpdatePanel)
//
// To eliminate per-section boilerplate, set the strategy callbacks
// (LoadingText, RefreshCmd, PruneCmd, HandleMsg, HandleKey).
// The shared Init, SetSize, View, Reset, and Update methods on Section will then
// handle the full lifecycle; each concrete section only needs handleMsg and
// handleKey for its domain-specific logic.
type Section struct {
	name sections.SectionName

	List           list.Model
	delegate       list.DefaultDelegate
	isFilter       bool
	focus          focusTarget
	width          int
	height         int
	listOuterWidth int

	panels         []sections.Panel
	activePanelIdx int
	panelWidth     int
	panelHeight    int

	LoadingText string
	RefreshCmd  func() tea.Cmd
	PruneCmd    func() tea.Cmd
	// HandleMsg handles section-specific messages inside Update.
	// Return Handled=true when the message was consumed.
	HandleMsg func(msg tea.Msg) UpdateResult
	// HandleKey handles section-specific key bindings inside Update.
	// It is called before the shared filter/refresh/prune/navigation keys, so it
	// can intercept any key (e.g. exec-panel routing in the containers section).
	// Return Handled=true when the key was consumed.
	HandleKey func(msg tea.KeyPressMsg) UpdateResult
}

// UpdateResult describes the outcome of a section-specific handler.
type UpdateResult struct {
	Cmd                tea.Cmd
	Handled            bool
	StartSpinner       bool
	StopSpinner        bool
	RefreshAllSections bool
}

type focusTarget int

const (
	focusList focusTarget = iota
	focusPanel
)

func New(
	name sections.SectionName,
	panels []sections.Panel,
) *Section {
	delegate := list.NewDefaultDelegate()
	l := list.New([]list.Item{}, delegate, 0, 0)
	l.SetShowTitle(false)
	l.SetShowHelp(false)
	l.SetShowStatusBar(true)

	return &Section{
		name:           name,
		List:           l,
		delegate:       delegate,
		panels:         panels,
		activePanelIdx: 0,
		focus:          focusList,
	}
}

// Init implements the bubbletea Model Init method. It fires RefreshCmd to
// load data asynchronously (with spinner).
func (b *Section) Init() tea.Cmd {
	var refreshCmd tea.Cmd
	if b.RefreshCmd != nil {
		refreshCmd = b.WithSpinner(b.RefreshCmd())
	}
	return refreshCmd
}

// SetSize sets dimensions, using a split-pane layout when panels are
// configured and a single-column layout otherwise.
func (b *Section) SetSize(width, height int) {
	if len(b.panels) > 0 {
		b.setSizeWithPanels(width, height)
	} else {
		b.setListSize(width, height)
	}
}

// View renders the section.
func (b *Section) View() string {
	if len(b.panels) > 0 {
		return b.renderWithPanels()
	}
	b.setListSize(b.width, b.height)
	return lipgloss.JoinHorizontal(lipgloss.Top, b.renderList())
}

// Reset resets internal state to the initial condition.
func (b *Section) Reset() tea.Cmd {
	b.isFilter = false
	b.List.ResetFilter()
	b.focus = focusList
	if len(b.panels) > 0 {
		cmd := b.ActivePanel().Close()
		b.setSizeWithPanels(b.width, b.height)
		return cmd
	}
	b.setListSize(b.width, b.height)
	return nil
}

// Update handles messages. It drives the shared scaffolding (panel navigation,
// filter mode, refresh, prune, list navigation) and delegates domain-specific
// work to the HandleMsg and HandleKey callbacks.
func (b *Section) Update(msg tea.Msg) tea.Cmd {
	var cmds []tea.Cmd

	if b.HandleMsg != nil {
		if result := b.HandleMsg(msg); result.Handled {
			cmds = append(cmds, b.applyUpdateResult(result))
			return tea.Batch(cmds...)
		}
	}

	if handled, filterCmds := b.handleFilterKey(msg); handled {
		return tea.Batch(filterCmds...)
	}

	if handled, captureCmd := b.handleCapturedInput(msg); handled {
		return captureCmd
	}

	if mouseMsg, ok := msg.(tea.MouseMsg); ok {
		return b.handleMouse(mouseMsg)
	}

	//nolint:nestif // The complexity is acceptable because Update function
	// handles all the logic
	if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
		log.Printf("[%s] KeyMsg: key=%q", b.name, keyMsg.String())

		if len(b.panels) > 0 && key.Matches(keyMsg, keys.Keys.Tab) {
			b.toggleFocus()
			return nil
		}

		if b.IsPanelFocused() {
			if handled, cmd := b.handlePanelKeys(keyMsg); handled {
				return cmd
			}
		}

		if b.HandleKey != nil {
			if result := b.HandleKey(keyMsg); result.Handled {
				cmds = append(cmds, b.applyUpdateResult(result))
				return tea.Batch(cmds...)
			}
		}

		switch {
		case key.Matches(keyMsg, keys.Keys.Refresh):
			if b.RefreshCmd != nil {
				return b.WithSpinner(b.RefreshCmd())
			}

		case key.Matches(keyMsg, keys.Keys.CopyID) && b.focus == focusList:
			messageDuration := time.Second * 1
			selected := b.List.SelectedItem()
			if selected == nil {
				return func() tea.Msg {
					return message.NewShowBannerMsg("No item selected", true, messageDuration)
				}
			}

			listItem, itemOk := selected.(sections.ListItem)
			if !itemOk {
				return func() tea.Msg {
					return message.NewShowBannerMsg("invalid item", true, messageDuration)
				}
			}

			err := clipboard.WriteAll(listItem.ID())

			if err != nil {
				return func() tea.Msg {
					return message.NewShowBannerMsg(
						fmt.Sprintf("fail to copy ID %s", err.Error()),
						true,
						messageDuration,
					)
				}
			}

			return func() tea.Msg {
				return message.NewShowBannerMsg(
					"ID copied to clipboard",
					false,
					messageDuration,
				)
			}

		case key.Matches(keyMsg, keys.Keys.Prune):
			if b.PruneCmd != nil {
				return b.PruneCmd()
			}
		case key.Matches(keyMsg, keys.Keys.Up, keys.Keys.Down):
			if len(b.panels) > 0 {
				if b.focus == focusPanel {
					return b.ActivePanel().Update(keyMsg)
				}
				currentPanel := b.ActivePanel()
				var listCmd tea.Cmd
				b.List, listCmd = b.List.Update(keyMsg)
				return tea.Batch(listCmd, tea.Sequence(currentPanel.Close(), b.clearActivePanel()))
			}
			var listCmd tea.Cmd
			b.List, listCmd = b.List.Update(keyMsg)
			return listCmd
		// Filtering only applies to the list; while a panel is focused the key
		// falls through to the panel instead of toggling the list filter.
		case key.Matches(keyMsg, keys.Keys.Filter) && b.focus == focusList:
			return tea.Batch(b.toggleFilter(keyMsg)...)
		}
	}

	if len(b.panels) > 0 {
		_, isKey := msg.(tea.KeyPressMsg)
		shouldRouteToPanelOnFallback := !isKey || b.focus == focusPanel
		if shouldRouteToPanelOnFallback {
			cmds = append(cmds, b.ActivePanel().Update(msg))
		}
	}

	return tea.Batch(cmds...)
}

func (b *Section) UpdateItems(items []list.Item) []tea.Cmd {
	cmds := []tea.Cmd{b.List.SetItems(items)}
	if len(items) > 0 {
		cmds = append(cmds, b.UpdateActivePanel())
	} else {
		cmds = append(cmds, b.Reset())
	}

	return cmds
}

// ActivePanel returns the currently active detail panel.
func (b *Section) ActivePanel() sections.Panel {
	return b.panels[b.activePanelIdx]
}

// ActivePanelName returns the active panel name or an empty string when the
// section has no panels.
func (b *Section) ActivePanelName() string {
	if len(b.panels) == 0 {
		return ""
	}
	return b.ActivePanel().Name()
}

// RemoveItemAndUpdatePanel removes the item at idx from the list, clamps the
// selection, and re-initialises the active panel for the new selection.
// When the list becomes empty it closes the active panel instead.
func (b *Section) RemoveItemAndUpdatePanel(idx int) tea.Cmd {
	b.List.RemoveItem(idx)
	if len(b.List.Items()) == 0 {
		return b.ActivePanel().Close()
	}
	b.List.Select(min(idx, len(b.List.Items())-1))
	return b.UpdateActivePanel()
}

// RemoveItem removes the item at idx from the list and clamps the selection.
// Use this for sections without a detail panel; for panel sections use
// RemoveItemAndUpdatePanel instead.
func (b *Section) RemoveItem(idx int) {
	b.List.RemoveItem(idx)
	if len(b.List.Items()) > 0 {
		b.List.Select(min(idx, len(b.List.Items())-1))
	}
}

// UpdateActivePanel pass the active selected ListItem to
// the active panel's Init method.
// Returns nil when no item is selected or there are no panels.
func (b *Section) UpdateActivePanel() tea.Cmd {
	if len(b.panels) == 0 {
		return nil
	}
	selected := b.List.SelectedItem()
	if selected == nil {
		return nil
	}

	listItem, ok := selected.(sections.ListItem)
	if !ok {
		return nil
	}

	return b.ActivePanel().Init(listItem)
}

// clearActivePanel sets the active panel index to 0 and initializes it.
// Returns nil (after resetting the index) when no item is selected, or when
// there are no panels.
func (b *Section) clearActivePanel() tea.Cmd {
	if len(b.panels) == 0 {
		return nil
	}
	b.activePanelIdx = 0
	selected := b.List.SelectedItem()
	if selected == nil {
		return nil
	}
	listItem, ok := selected.(sections.ListItem)
	if !ok {
		return nil
	}
	return b.ActivePanel().Init(listItem)
}

func (b *Section) IsFilter() bool {
	return b.isFilter
}

func (b *Section) IsPanelFocused() bool {
	return len(b.panels) > 0 && b.focus == focusPanel
}

// CapturesInput reports whether the focused panel captures all keyboard input.
func (b *Section) CapturesInput() bool {
	if !b.IsPanelFocused() {
		return false
	}
	capturer, ok := b.ActivePanel().(sections.InputCapturer)
	return ok && capturer.CapturesInput()
}

// handleCapturedInput routes key presses and pastes while the focused panel
// captures input. ReleaseInput closes the panel, switches back to the first
// (details) panel and returns focus to the list; everything else goes
// straight to the panel. Pastes are dropped when no panel is capturing so they
// do not leak into an unfocused terminal.
// Returns (true, cmd) when the message was consumed.
func (b *Section) handleCapturedInput(msg tea.Msg) (bool, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.KeyPressMsg:
		if !b.CapturesInput() {
			return false, nil
		}
		if key.Matches(msg, keys.Keys.ReleaseInput) {
			log.Printf("[%s] releasing captured input", b.name)
			b.focus = focusList
			// Close the capturing panel and go back to the first (details)
			// panel so it is obvious the terminal is no longer active.
			currentPanel := b.ActivePanel()
			return true, tea.Sequence(currentPanel.Close(), b.clearActivePanel())
		}
		return true, b.ActivePanel().Update(msg)
	case tea.PasteMsg:
		if !b.CapturesInput() {
			return true, nil
		}
		return true, b.ActivePanel().Update(msg)
	}
	return false, nil
}

// handleMouse routes a mouse event, whose coordinates are relative to the
// section origin, to whatever sits under the pointer: wheel events and left
// clicks over the list move its selection, left clicks on a panel tab switch
// to that panel,
// and events over the detail panel are forwarded to the active panel
// translated to the panel's own origin.
func (b *Section) handleMouse(msg tea.MouseMsg) tea.Cmd {
	if len(b.panels) == 0 || msg.Mouse().X < b.listOuterWidth {
		return b.handleListMouse(msg)
	}

	menuHeight := lipgloss.Height(b.detailsMenu())
	if msg.Mouse().Y < menuHeight {
		click, isClick := msg.(tea.MouseClickMsg)
		if !isClick || click.Button != tea.MouseLeft {
			return nil
		}
		return b.selectPanel(b.panelTabAt(click.X - b.listOuterWidth))
	}

	panelMsg, ok := helper.OffsetMouseMsg(msg, b.listOuterWidth, menuHeight)
	if !ok {
		return nil
	}
	return b.ActivePanel().Update(panelMsg)
}

// scrollList moves the list selection one item per wheel step. Like keyboard
// navigation, a selection change resets the detail panel to the first panel
// for the new item.
func (b *Section) scrollList(msg tea.MouseWheelMsg) tea.Cmd {
	prevIdx := b.List.Index()
	switch msg.Button { //nolint:exhaustive // only vertical wheel buttons scroll; default ignores the rest
	case tea.MouseWheelUp:
		b.List.CursorUp()
	case tea.MouseWheelDown:
		b.List.CursorDown()
	default:
		return nil
	}

	return b.reloadPanelIfMoved(prevIdx)
}

// handleListMouse handles a mouse event over the list: the wheel scrolls the
// selection and a left click selects the item under the pointer.
func (b *Section) handleListMouse(msg tea.MouseMsg) tea.Cmd {
	switch msg := msg.(type) {
	case tea.MouseWheelMsg:
		return b.scrollList(msg)
	case tea.MouseClickMsg:
		if msg.Button != tea.MouseLeft {
			return nil
		}
		idx := b.listItemAt(msg.Y)
		if idx < 0 {
			return nil
		}
		b.focus = focusList
		prevIdx := b.List.Index()
		b.List.Select(idx)
		return b.reloadPanelIfMoved(prevIdx)
	}
	return nil
}

// reloadPanelIfMoved mirrors keyboard navigation: when the selection is no
// longer prevIdx, it closes the active panel and opens the first panel for
// the newly selected item.
func (b *Section) reloadPanelIfMoved(prevIdx int) tea.Cmd {
	if len(b.panels) == 0 || b.List.Index() == prevIdx {
		return nil
	}
	currentPanel := b.ActivePanel()
	return tea.Sequence(currentPanel.Close(), b.clearActivePanel())
}

// listItemAt returns the index, into the list's visible items, of the item
// drawn at row y of the section, or -1 when y falls on the list chrome, the
// gap between items or the empty space below the last item.
func (b *Section) listItemAt(y int) int {
	items := b.List.VisibleItems()
	if len(items) == 0 {
		return -1
	}
	start, end := b.List.Paginator.GetSliceBounds(len(items))
	top := b.listItemsTop(start, items[start])
	if top < 0 {
		return -1
	}

	row := y - theme.ListStyle.GetBorderTopSize() - theme.ListStyle.GetPaddingTop() - top
	stride := b.delegate.Height() + b.delegate.Spacing()
	if row < 0 || row%stride >= b.delegate.Height() {
		return -1
	}
	idx := start + row/stride
	if idx >= end {
		return -1
	}
	return idx
}

// listItemsTop returns the row of the list view where the item at index idx,
// the first one on the current page, is drawn, or -1 when it cannot be found.
// bubbles/list offers no hit-testing, so rather than recomputing the height of
// what it draws above the items (title or filter, status bar), the item is
// rendered with the list's own delegate and located in the view.
func (b *Section) listItemsTop(idx int, item list.Item) int {
	var rendered strings.Builder
	b.delegate.Render(&rendered, b.List, idx, item)
	want := strings.Split(rendered.String(), "\n")
	viewLines := strings.Split(b.List.View(), "\n")

	for top := 0; top+len(want) <= len(viewLines); top++ {
		if linesMatch(viewLines[top:top+len(want)], want) {
			return top
		}
	}
	return -1
}

// linesMatch reports whether got and want hold the same text, ignoring styling
// and the trailing padding lipgloss adds when laying out the list.
func linesMatch(got, want []string) bool {
	for i := range want {
		if strings.TrimRight(ansi.Strip(got[i]), " ") != strings.TrimRight(ansi.Strip(want[i]), " ") {
			return false
		}
	}
	return true
}

func (b *Section) toggleFocus() {
	if b.focus == focusList {
		b.focus = focusPanel
		return
	}
	b.focus = focusList
}

// handleFilterKey processes keyboard events while filter mode is active.
// It forwards every key to the list and, when Esc is pressed, deactivates
// filter mode and clears the contextual key bindings.
//
// Returns (true, cmds) when filter mode was active and the event was consumed,
// or (false, nil) when filter mode is not active.
func (b *Section) handleFilterKey(msg tea.Msg) (bool, []tea.Cmd) {
	if !b.isFilter {
		return false, nil
	}
	var cmds []tea.Cmd
	var listCmd tea.Cmd
	b.List, listCmd = b.List.Update(msg)
	cmds = append(cmds, listCmd)

	if keyMsg, ok := msg.(tea.KeyPressMsg); ok {
		switch {
		case key.Matches(keyMsg, keys.Keys.Esc):
			b.isFilter = false
			cmds = append(cmds, func() tea.Msg { return message.ClearContextualKeyBindingsMsg{} })
		case key.Matches(keyMsg, keys.Keys.Enter):
			b.isFilter = false
			selectedIdx := b.List.GlobalIndex()
			b.List.ResetFilter()
			b.List.Select(selectedIdx)
			cmds = append(cmds, func() tea.Msg { return message.ClearContextualKeyBindingsMsg{} })
			if len(b.panels) > 0 {
				currentPanel := b.ActivePanel()
				cmds = append(cmds, b.switchPanel(currentPanel))
			}
		}
	}

	return true, cmds
}

// toggleFilter enables filter mode, forwards the triggering key to the list,
// and appends the contextual Esc key binding.  Call this when handling the
// Filter key binding in a section's Update method.
func (b *Section) toggleFilter(msg tea.KeyPressMsg) []tea.Cmd {
	b.isFilter = !b.isFilter
	var listCmd tea.Cmd
	b.List, listCmd = b.List.Update(msg)
	cmds := []tea.Cmd{listCmd}
	if b.isFilter {
		cmds = append(cmds, b.extendFilterHelpCommand())
	}
	return cmds
}

// extendFilterHelpCommand returns a tea.Cmd that adds the Esc and Enter key binding to
// the contextual help bar while filter mode is active.
func (b *Section) extendFilterHelpCommand() tea.Cmd {
	return func() tea.Msg {
		return message.AddContextualKeyBindingsMsg{Bindings: []key.Binding{
			key.NewBinding(key.WithKeys("↑↓"), key.WithHelp("↑↓", "navigation")),
			key.NewBinding(key.WithKeys("enter"), key.WithHelp("enter", "select item")),
			keys.Keys.Esc,
		}}
	}
}

func (b *Section) showSpinnerCmd() tea.Cmd {
	return func() tea.Msg {
		return message.ShowSpinnerMsg{
			ID:   string(b.name),
			Text: b.LoadingText,
			Scope: message.SpinnerScope{
				Section: string(b.name),
			},
		}
	}
}

func (b *Section) cancelSpinnerCmd() tea.Cmd {
	return func() tea.Msg {
		return message.CancelSpinnerMsg{ID: string(b.name)}
	}
}

func (b *Section) refreshAllSectionsCmd() tea.Cmd {
	return func() tea.Msg {
		return message.BubbleUpMsg{
			KeyMsg:     tea.KeyPressMsg{Code: 'r', Text: "r"},
			OnlyActive: false,
		}
	}
}

// WithSpinner starts the section spinner before running cmd.
func (b *Section) WithSpinner(cmd tea.Cmd) tea.Cmd {
	if cmd == nil {
		return nil
	}
	return tea.Batch(b.showSpinnerCmd(), cmd)
}

const maxUpdateCommands = 4

func (b *Section) applyUpdateResult(result UpdateResult) tea.Cmd {
	cmds := make([]tea.Cmd, 0, maxUpdateCommands)
	if result.StartSpinner {
		cmds = append(cmds, b.showSpinnerCmd())
	}
	cmds = append(cmds, result.Cmd)
	if result.StopSpinner {
		cmds = append(cmds, b.cancelSpinnerCmd())
	}
	if result.RefreshAllSections {
		cmds = append(cmds, b.refreshAllSectionsCmd())
	}

	return tea.Batch(cmds...)
}

// setListSize stores the terminal dimensions and resizes the list, accounting
// for the list style's frame (padding + borders).
func (b *Section) setListSize(width, height int) {
	b.width = width
	b.height = height
	listX, listY := theme.ListStyle.GetFrameSize()
	b.listOuterWidth = width
	b.List.SetSize(width-listX, height-listY)
}

// renderList renders the list content.
func (b *Section) renderList() string {
	borderColor := theme.Border
	if b.focus == focusList {
		borderColor = theme.BorderActive
	}
	// Width() on ListStyle is the total outer width (border included). Passing
	// b.List.Width() (inner) would make lipgloss compute a wrapAt 2 chars too
	// narrow, wrapping lines that exactly fill the list.
	return theme.ListStyle.
		BorderForeground(borderColor).
		Width(b.listOuterWidth).
		Render(b.List.View())
}

// panelTabs renders one tab per panel, highlighting the active one.
func (b *Section) panelTabs() []string {
	activeStyle := theme.HeaderItemStyle
	if b.focus == focusPanel {
		activeStyle = theme.HeaderActiveItemStyle
	}

	tabs := make([]string, 0, len(b.panels))
	for idx, p := range b.panels {
		if idx == b.activePanelIdx {
			tabs = append(tabs, activeStyle.Render(p.Name()))
		} else {
			tabs = append(tabs, theme.HeaderItemStyle.Render(p.Name()))
		}
	}
	return tabs
}

func panelTabSeparator() string {
	return theme.HeaderSeparatorStyle.Render("│")
}

// detailsMenu renders the tab bar that appears above the active detail panel.
func (b *Section) detailsMenu() string {
	tabs := b.panelTabs()
	sep := panelTabSeparator()

	var menu []string
	for idx, tab := range tabs {
		if idx > 0 {
			menu = append(menu, sep)
		}
		menu = append(menu, tab)
	}

	detailsMenu := lipgloss.JoinHorizontal(lipgloss.Top, menu...)
	return theme.HeaderBarStyle.Width(b.panelWidth).Render(detailsMenu)
}

// panelTabAt returns the index of the panel tab at column x of the details
// menu, or -1 when x falls on a separator or past the last tab. Widths come
// from the same rendered tabs detailsMenu lays out, so the hit areas follow
// any style change.
func (b *Section) panelTabAt(x int) int {
	x -= theme.HeaderBarStyle.GetBorderLeftSize() + theme.HeaderBarStyle.GetPaddingLeft()
	sepWidth := lipgloss.Width(panelTabSeparator())

	start := 0
	for idx, tab := range b.panelTabs() {
		end := start + lipgloss.Width(tab)
		if x >= start && x < end {
			return idx
		}
		start = end + sepWidth
	}
	return -1
}

// selectPanel focuses the detail panel and makes the panel at idx active,
// closing the previous one and initialising the new one for the selected
// item. Indexes outside the panel range are ignored.
func (b *Section) selectPanel(idx int) tea.Cmd {
	if idx < 0 || idx >= len(b.panels) {
		return nil
	}
	b.focus = focusPanel
	if idx == b.activePanelIdx {
		return nil
	}

	currentPanel := b.ActivePanel()
	b.activePanelIdx = idx
	log.Printf("[%s] switching panel to: %q", b.name, b.panels[idx].Name())
	return b.switchPanel(currentPanel)
}

// setSizeWithPanels sets dimensions for a section that shows a list alongside
// a detail panel.  It calculates the split widths, resizes both the list and
// the active panel, and stores panelWidth/panelHeight for use in View.
func (b *Section) setSizeWithPanels(width, height int) {
	b.width = width
	b.height = height

	// lipgloss.Height already includes HeaderBarStyle's vertical frame size,
	// so only horizontal frame size (menuX) is needed from GetFrameSize.
	menuHeight := lipgloss.Height(b.detailsMenu())
	menuX, _ := theme.HeaderBarStyle.GetFrameSize()

	// Account for padding and borders
	listX, listY := theme.ListStyle.GetFrameSize()

	// Panel Style
	panelX, panelY := theme.NoBorders.GetFrameSize()

	listWidth := int(float64(width) * theme.SplitRatio)
	detailWidth := width - listWidth

	b.listOuterWidth = listWidth
	b.List.SetSize(listWidth-listX, height-listY)
	b.panelWidth = detailWidth - panelX - menuX
	b.panelHeight = height - menuHeight - panelY
	b.ActivePanel().SetSize(b.panelWidth, b.panelHeight)
}

// switchPanel closes previous and initialises the now-active panel in order.
// The two must not be batched: panels emit contextual key binding messages on
// Close (clear) and Init (add), and batched commands run concurrently, so the
// previous panel's clear could land after the new panel's add and wipe it.
func (b *Section) switchPanel(previous sections.Panel) tea.Cmd {
	return tea.Sequence(previous.Close(), b.UpdateActivePanel())
}

// handlePanelKeys handles PanelNext and PanelPrev key bindings, cycling through
// b.panels.  b.name is used for log output.
// Returns (true, cmd) when a panel key was matched, (false, nil) otherwise.
func (b *Section) handlePanelKeys(msg tea.KeyPressMsg) (bool, tea.Cmd) {
	switch {
	case key.Matches(msg, keys.Keys.PanelNext):
		return true, b.selectPanel((b.activePanelIdx + 1) % len(b.panels))
	case key.Matches(msg, keys.Keys.PanelPrev):
		return true, b.selectPanel((b.activePanelIdx - 1 + len(b.panels)) % len(b.panels))
	}
	return false, nil
}

// renderWithPanels renders the full split-pane view: list on the left and the
// tab menu plus active panel on the right.
func (b *Section) renderWithPanels() string {
	b.setSizeWithPanels(b.width, b.height)

	listView := b.renderList()

	detailContent := b.ActivePanel().View()

	details := theme.NoBorders.
		Width(b.panelWidth).
		Height(b.panelHeight).
		Render(detailContent)

	return lipgloss.JoinHorizontal(
		lipgloss.Top,
		listView,
		lipgloss.JoinVertical(lipgloss.Top, b.detailsMenu(), details),
	)
}
