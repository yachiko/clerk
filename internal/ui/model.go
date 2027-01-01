package ui

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/yachiko/clerk/internal/aws"
	"github.com/yachiko/clerk/internal/cache"
	"github.com/yachiko/clerk/internal/config"
	"github.com/yachiko/clerk/internal/util"
)

// Model is the main UI model
type Model struct {
	state     State
	client    *aws.Client
	cache     *cache.Manager
	config    *config.Config
	clipboard *util.ClipboardManager

	searchInput   textinput.Model
	ready         bool
	quitting      bool
	refreshing    bool
	firstLoad     bool // the running refresh started without any entries
	refreshCancel context.CancelFunc
}

// NewModel creates a new browse model
func NewModel(client *aws.Client, cacheMgr *cache.Manager, cfg *config.Config) Model {
	// Initialize search input
	ti := textinput.New()
	ti.Placeholder = "Search (glob patterns supported)..."
	ti.CharLimit = 100

	return Model{
		state: State{
			Mode:          ViewModeList,
			PreviousMode:  ViewModeList,
			ExpandedPaths: make(map[string]bool),
			SortType:      SortByName,
			SortAscending: true,
		},
		client:      client,
		cache:       cacheMgr,
		config:      cfg,
		clipboard:   util.NewClipboardManager(cfg.ClipboardTimeout),
		searchInput: ti,
	}
}

// Close clears a value that is still on the clipboard. Call it once the program
// has ended, however it ended.
func (m Model) Close() error {
	return m.clipboard.Close()
}

// Init implements tea.Model
func (m Model) Init() tea.Cmd {
	return tea.Batch(
		m.loadEntries,
		m.checkBackgroundRefresh,
	)
}

// loadEntries loads entries from cache
func (m Model) loadEntries() tea.Msg {
	return entriesLoadedMsg{entries: m.cache.GetAll()}
}

// checkBackgroundRefresh checks if cache should be refreshed in background
func (m Model) checkBackgroundRefresh() tea.Msg {
	// Skip if auto-refresh is disabled
	if !m.config.BrowseAutoRefresh {
		return nil
	}

	// Check if cache is empty (first run)
	if len(m.cache.GetAll()) == 0 {
		return backgroundRefreshStartMsg{}
	}

	// The cache tracks never-refreshed and incomplete snapshots explicitly.
	// Do not treat mutation-only entries with a zero refresh time as fresh.
	cacheAge := m.cache.GetAge()
	if !m.cache.IsExpired() && cacheAge < m.config.BrowseRefreshCooldown {
		// Cache is fresh, no refresh needed
		return nil
	}

	// Cache is stale, trigger background refresh
	return backgroundRefreshStartMsg{}
}

// doBackgroundRefresh performs cache refresh in background with live progress
func (m Model) doBackgroundRefresh(ctx context.Context) tea.Cmd {
	return func() tea.Msg {
		// This will be replaced by the streaming version
		return startRefreshWithProgress(ctx, m.cache, m.client, m.config)
	}
}

// startRefreshWithProgress starts the refresh and returns a sub for progress updates
func startRefreshWithProgress(ctx context.Context, cacheMgr *cache.Manager, client *aws.Client, cfg *config.Config) tea.Msg {
	// Create a channel for progress
	progressCh := make(chan refreshEvent, 100)

	// Start refresh in background
	go func() {
		progressCallback := func(current, total int) {
			select {
			case progressCh <- refreshEvent{current: current, total: total}:
			default:
				// Channel full, skip this update
			}
		}

		// Use the actual region from the client, not config
		err := cacheMgr.Refresh(ctx, client, client.GetRegion(), cfg.ParallelFetches, progressCallback)

		// Signal completion
		progressCh <- refreshEvent{done: true, err: err}
		close(progressCh)
	}()

	// Return a message that starts listening for progress
	return refreshProgressChannelMsg{ch: progressCh}
}

// refreshProgressChannelMsg carries the progress channel
type refreshProgressChannelMsg struct {
	ch chan refreshEvent
}
type refreshEvent struct {
	current int
	total   int // 0 while parameters are discovered, then the number of tag requests
	done    bool
	err     error
}

// waitForProgress returns a command that waits for the next progress update
func waitForProgress(ch chan refreshEvent) tea.Cmd {
	return func() tea.Msg {
		event, ok := <-ch
		if !ok {
			return nil
		}
		if event.done {
			return backgroundRefreshCompleteMsg{err: event.err}
		}
		return backgroundRefreshProgressMsg{current: event.current, total: event.total, ch: ch}
	}
}

type entriesLoadedMsg struct {
	entries []cache.CacheEntry
}

type backgroundRefreshStartMsg struct{}
type backgroundRefreshProgressMsg struct {
	current int
	total   int
	ch      chan refreshEvent
}
type backgroundRefreshCompleteMsg struct {
	err error
}

type statusMsg string
type errorMsg string
type clearStatusMsg struct{}
type describeLoadedMsg struct {
	name       string
	generation uint64
	value      string // plaintext, or empty when loaded is false
	loaded     bool
	binary     bool
	history    []HistoryEntry
}

type describeLoadFailedMsg struct {
	name       string
	generation uint64
	text       string
}

type versionValueLoadedMsg struct {
	name       string
	generation uint64
	version    int64
	value      string // plaintext, unless err is set
	err        error
}

// copyValueReadyMsg carries a plaintext value fetched only to be copied.
type copyValueReadyMsg struct {
	value string
}

type editCompleteMsg struct {
	name     string
	newValue string
	version  int64
	err      error
}

type editPreparedMsg struct {
	name     string
	original aws.Parameter
	session  *util.EditorSession
	err      error
}

type deleteCompleteMsg struct {
	name string
	err  error
}

type moveCompleteMsg struct {
	source      string
	target      string
	destination *aws.Parameter
	partial     bool // the destination was written but the source was not deleted
	err         error
}

type copyCompleteMsg struct {
	source      string
	target      string
	destination *aws.Parameter
	partial     bool // the destination was written but a later step failed
	err         error
}

// Label operation messages
type labelCompleteMsg struct {
	action  string
	label   string
	version int64
	err     error
}

// Status wording for completed label and tag actions.
var (
	labelActionPhrases = map[string]string{"add": "added to", "remove": "removed from", "move": "moved to"}
	tagActionPhrases   = map[string]string{"add": "added", "remove": "removed"}
)

type tagCompleteMsg struct {
	action string
	key    string
	err    error
}

type tagsRefreshMsg struct {
	name       string
	generation uint64
	tags       map[string]string
}

type historyRefreshMsg struct {
	name       string
	generation uint64
	history    []aws.ParameterHistory
}

// Update implements tea.Model
func (m Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	if _, ok := msg.(tea.KeyMsg); ok && m.state.ErrorHeld {
		m.state.ErrorMessage, m.state.ErrorHeld = "", false
	}

	// Handle search input when active (before key processing)
	if m.state.SearchActive {
		if keyMsg, ok := msg.(tea.KeyMsg); ok {
			// Special handling for search mode
			switch keyMsg.String() {
			case "esc", "ctrl+c":
				m.state.SearchActive = false
				m.state.CurrentSuggestion = ""
				m.state.SuggestionAlternatives = nil
				m.state.SuggestionIndex = -1
				m.searchInput.Blur()
				return m, nil
			case "enter":
				m.state.SearchActive = false
				m.state.CurrentSuggestion = ""
				m.state.SuggestionAlternatives = nil
				m.state.SuggestionIndex = -1
				m.searchInput.Blur()
				return m, nil
			case "tab", "right":
				// Accept current suggestion
				if m.state.CurrentSuggestion != "" {
					m.searchInput.SetValue(m.state.CurrentSuggestion)
					m.searchInput.CursorEnd()
					m.state.SearchQuery = m.state.CurrentSuggestion
					m.updatePathSuggestions()
					m.filterEntries()
				}
				return m, nil
			case "down":
				// Cycle to next alternative
				if len(m.state.SuggestionAlternatives) > 0 {
					m.state.SuggestionIndex++
					if m.state.SuggestionIndex >= len(m.state.SuggestionAlternatives) {
						m.state.SuggestionIndex = 0
					}
					m.state.CurrentSuggestion = m.state.SuggestionAlternatives[m.state.SuggestionIndex]
					return m, nil
				}
				// No suggestions, exit search and navigate down
				m.state.SearchActive = false
				m.searchInput.Blur()
				if m.state.SelectedIndex < len(m.state.FilteredItems)-1 {
					m.state.SelectedIndex++
					m.adjustScroll()
				}
				return m, nil
			case "up":
				// Cycle to previous alternative
				if len(m.state.SuggestionAlternatives) > 0 {
					m.state.SuggestionIndex--
					if m.state.SuggestionIndex < 0 {
						m.state.SuggestionIndex = len(m.state.SuggestionAlternatives) - 1
					}
					m.state.CurrentSuggestion = m.state.SuggestionAlternatives[m.state.SuggestionIndex]
					return m, nil
				}
				// No suggestions, exit search and navigate up
				m.state.SearchActive = false
				m.searchInput.Blur()
				if m.state.SelectedIndex > 0 {
					m.state.SelectedIndex--
					m.adjustScroll()
				}
				return m, nil
			}
			// Pass other keys to search input
			var cmd tea.Cmd
			m.searchInput, cmd = m.searchInput.Update(msg)

			// Update filter and suggestions on input change
			if m.state.SearchQuery != m.searchInput.Value() {
				m.state.SearchQuery = m.searchInput.Value()
				m.updatePathSuggestions()
				m.filterEntries()
			}
			return m, cmd
		}
	}

	switch msg := msg.(type) {
	case tea.KeyMsg:
		return m.handleKeyPress(msg)

	case tea.MouseMsg:
		// bubbletea v1.x deprecated msg.Type / tea.MouseWheelUp in favor of
		// msg.Button / tea.MouseButtonWheelUp. Wheel events still arrive as
		// MouseActionPress so we don't need to filter on action.
		switch m.state.Mode {
		case ViewModeDescribe:
			// Describe view: scroll value vertically or horizontally
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				// Shift + wheel: horizontal scroll
				if msg.Shift && !m.state.ValueLineWrap {
					if m.state.ValueHorizontalScroll > 0 {
						m.state.ValueHorizontalScroll--
					}
				} else {
					// Normal wheel: vertical scroll
					if m.state.ValueScrollOffset > 0 {
						m.state.ValueScrollOffset--
					}
				}
				return m, nil
			case tea.MouseButtonWheelDown:
				// Shift + wheel: horizontal scroll
				if msg.Shift && !m.state.ValueLineWrap {
					m.state.ValueHorizontalScroll++
				} else {
					// Normal wheel: vertical scroll
					m.state.ValueScrollOffset++
				}
				return m, nil
			}
		case ViewModeList, ViewModeTree:
			// Browse view: scroll through entries
			switch msg.Button {
			case tea.MouseButtonWheelUp:
				if m.state.SelectedIndex > 0 {
					m.state.SelectedIndex--
					m.adjustScroll()
				}
				return m, nil
			case tea.MouseButtonWheelDown:
				maxIndex := len(m.state.FilteredItems) - 1
				if m.state.Mode == ViewModeTree {
					maxIndex = len(m.state.TreeNodes) - 1
				}
				if m.state.SelectedIndex < maxIndex {
					m.state.SelectedIndex++
					m.adjustScroll()
				}
				return m, nil
			}
		}
		return m, nil

	case tea.WindowSizeMsg:
		m.state.Width = msg.Width
		m.state.Height = msg.Height
		m.ready = true
		return m, nil

	case entriesLoadedMsg:
		m.state.Entries = msg.entries
		m.state.CacheAge = m.cache.GetAge()
		m.filterEntries()
		return m, nil

	case backgroundRefreshStartMsg:
		if m.refreshing {
			return m, nil
		}
		m.refreshing = true
		refreshCtx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		m.refreshCancel = cancel
		// Show appropriate message based on whether cache is empty
		if len(m.state.Entries) == 0 {
			m.state.StatusMessage = "Loading parameters from AWS..."
		} else {
			m.state.StatusMessage = "Refreshing cache in background..."
		}
		return m, m.doBackgroundRefresh(refreshCtx)

	case refreshProgressChannelMsg:
		// Start listening for progress updates
		m.firstLoad = len(m.state.Entries) == 0
		return m, waitForProgress(msg.ch)

	case backgroundRefreshProgressMsg:
		progress := fmt.Sprintf("%d parameters found", msg.current)
		if msg.total > 0 {
			progress = fmt.Sprintf("tags %d of %d", msg.current, msg.total)
			if m.firstLoad && len(m.state.Entries) == 0 {
				// The inventory is saved before the tags are fetched. Show it
				// now, and the tags once they are all there.
				m.reloadEntries()
			}
		}
		if m.firstLoad {
			m.state.StatusMessage = fmt.Sprintf("Loading parameters from AWS... (%s)", progress)
		} else {
			m.state.StatusMessage = fmt.Sprintf("Refreshing cache... (%s)", progress)
		}
		// Continue waiting for more progress
		return m, waitForProgress(msg.ch)

	case backgroundRefreshCompleteMsg:
		if m.refreshCancel != nil {
			m.refreshCancel()
			m.refreshCancel = nil
		}
		m.refreshing = false
		// The inventory is saved before the tags are fetched, so it is current
		// even if the refresh was interrupted after that.
		tagsIncomplete := errors.Is(msg.err, cache.ErrTagsIncomplete)
		if msg.err != nil && !tagsIncomplete {
			m.state.OfflineMode = len(m.state.Entries) > 0
			if m.state.OfflineMode {
				return m, func() tea.Msg {
					return errorMsg("Refresh failed, showing cached parameters: " + errorDetail(msg.err))
				}
			}
			m.state.ErrorMessage = "Refresh failed: " + errorDetail(msg.err)
			return m, nil
		}
		// Load entries from cache. An empty result is a valid answer from AWS,
		// not a sign of being offline.
		m.state.OfflineMode = false
		m.reloadEntries()
		switch count := len(m.state.Entries); {
		case tagsIncomplete:
			m.state.StatusMessage = fmt.Sprintf("%d parameters loaded, but tags are incomplete; the next refresh adds them", count)
		case count == 0:
			m.state.StatusMessage = "Cache refreshed - no parameters in this account and region"
		default:
			m.state.StatusMessage = fmt.Sprintf("Cache refreshed - %d parameters loaded", count)
		}
		return m, tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
			return clearStatusMsg{}
		})

	case statusMsg:
		m.state.StatusMessage = string(msg)
		m.state.ErrorMessage, m.state.ErrorHeld = "", false
		return m, tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
			return clearStatusMsg{}
		})

	case errorMsg:
		m.state.ErrorMessage = strings.Join(strings.Fields(string(msg)), " ") // on one line
		m.state.StatusMessage = ""
		m.state.ErrorHeld = m.isLongError(m.state.ErrorMessage)
		m.adjustScroll() // the error may have taken lines from the list
		if m.state.ErrorHeld {
			return m, nil
		}
		return m, tea.Tick(5*time.Second, func(t time.Time) tea.Msg {
			return clearStatusMsg{}
		})

	case clearStatusMsg:
		m.state.StatusMessage = ""
		if !m.state.ErrorHeld {
			m.state.ErrorMessage = ""
		}
		return m, nil

	case describeLoadedMsg:
		if msg.generation != m.state.DescribeGeneration || msg.name != m.state.DescribeParamName || m.state.Mode != ViewModeDescribe {
			return m, nil
		}
		m.state.DescribeValue = msg.value
		m.state.DescribeValueLoaded = msg.loaded
		m.state.DescribeBinary = msg.binary
		m.state.DescribeHistory = msg.history
		m.state.HistoryIndex = 0
		m.state.DescribeLoading = false
		if !m.state.DescribeMasked && !msg.loaded {
			// The value was unmasked while the metadata was still loading.
			return m.updateSelectedVersion()
		}
		return m, nil

	case describeLoadFailedMsg:
		if msg.generation != m.state.DescribeGeneration || msg.name != m.state.DescribeParamName || m.state.Mode != ViewModeDescribe {
			return m, nil
		}
		m.state.DescribeLoading = false
		return m, func() tea.Msg { return errorMsg(msg.text) }

	case versionValueLoadedMsg:
		if msg.generation != m.state.DescribeGeneration || msg.name != m.state.DescribeParamName || m.state.Mode != ViewModeDescribe {
			return m, nil
		}
		if msg.err != nil {
			if i := m.state.HistoryIndex; i < 0 || i >= len(m.state.DescribeHistory) || m.state.DescribeHistory[i].Version != msg.version {
				// The user moved on to another version, which loads separately.
				return m, nil
			}
			m.state.DescribeValueLoading = false
			return m, func() tea.Msg { return errorMsg("Load failed: " + errorDetail(msg.err)) }
		}
		for i := range m.state.DescribeHistory {
			if m.state.DescribeHistory[i].Version == msg.version {
				m.state.DescribeHistory[i].Value = msg.value
				m.state.DescribeHistory[i].ValueLoaded = true
			}
		}
		m.syncDescribeValue()
		return m, nil

	case copyValueReadyMsg:
		return m, m.copyValue(msg.value)

	case editCompleteMsg:
		if msg.err != nil {
			return m, func() tea.Msg { return errorMsg(changeErrorDetail(msg.err)) }
		}

		// Update cache
		for i := range m.state.Entries {
			if m.state.Entries[i].Name == msg.name {
				m.state.Entries[i].Version = msg.version
				m.state.Entries[i].LastModifiedDate = time.Now()
				break
			}
		}
		m.filterEntries()

		// Update cache manager
		if entry, ok := m.cache.Get(msg.name); ok {
			entry.Version = msg.version
			entry.LastModifiedDate = time.Now()
			_ = m.cache.Update(*entry)
		}
		if m.state.Mode == ViewModeDescribe && m.state.DescribeParamName == msg.name {
			m.state.DescribeValue = msg.newValue
			m.state.DescribeValueLoaded = true
			m.state.DescribeValueLoading = false
			m.state.DescribeLoading = false
			found := false
			for i := range m.state.DescribeHistory {
				if m.state.DescribeHistory[i].Version == msg.version {
					m.state.DescribeHistory[i].Value, m.state.DescribeHistory[i].ValueLoaded, m.state.HistoryIndex, found = msg.newValue, true, i, true
					break
				}
			}
			if !found {
				m.state.DescribeHistory = append([]HistoryEntry{{Version: msg.version, Value: msg.newValue, ValueLoaded: true, Modified: time.Now().Format(time.RFC3339)}}, m.state.DescribeHistory...)
				m.state.HistoryIndex = 0
			}
		}

		return m, func() tea.Msg {
			return statusMsg(fmt.Sprintf("Updated %s to version %d", msg.name, msg.version))
		}

	case editPreparedMsg:
		if msg.err != nil {
			return m, func() tea.Msg { return errorMsg(changeErrorDetail(msg.err)) }
		}
		// tea.ExecProcess releases and restores the terminal around an
		// interactive editor. Saving deliberately uses a fresh deadline after
		// the user returns, rather than consuming the editor's wall time.
		return m, tea.ExecProcess(msg.session.Command(), func(runErr error) tea.Msg {
			defer func() { _ = msg.session.Close() }()
			if runErr != nil {
				return editCompleteMsg{err: fmt.Errorf("editor error: %w", runErr)}
			}
			newValue, err := msg.session.Read()
			if err != nil {
				return editCompleteMsg{err: fmt.Errorf("failed to read edited value: %w", err)}
			}
			return m.saveEdit(msg.name, msg.original, newValue)
		})

	case deleteCompleteMsg:
		if msg.err != nil {
			return m, func() tea.Msg { return errorMsg("Delete failed: " + errorDetail(msg.err)) }
		}

		// Remove from cache
		_ = m.cache.Delete(msg.name)

		// Reload entries from cache
		return m, tea.Batch(
			m.loadEntries,
			func() tea.Msg {
				return statusMsg(fmt.Sprintf("Deleted %s", msg.name))
			},
		)

	case moveCompleteMsg:
		if msg.err != nil && !msg.partial {
			return m, func() tea.Msg { return errorMsg("Move failed: " + changeErrorDetail(msg.err)) }
		}

		cacheFailed := false
		// Remove from cache, unless the source still exists remotely
		if !msg.partial {
			if err := m.cache.Delete(msg.source); err != nil {
				cacheFailed = true
			}
		}
		if msg.destination != nil {
			if err := m.cache.Update(destinationEntry(msg.destination)); err != nil {
				cacheFailed = true
			}
		}

		if msg.partial {
			text := fmt.Sprintf("Move incomplete: %s was created, but %s was retained: %s", msg.target, msg.source, changeErrorDetail(msg.err))
			return m, tea.Batch(m.loadEntries, func() tea.Msg { return errorMsg(text) })
		}

		// Reload entries from cache
		status := fmt.Sprintf("Moved %s to %s", msg.source, msg.target)
		if cacheFailed {
			status += " (remote write succeeded; cache refresh needed)"
		}
		return m, tea.Batch(
			m.loadEntries,
			func() tea.Msg {
				return statusMsg(status)
			},
		)

	case copyCompleteMsg:
		if msg.err != nil && !msg.partial {
			return m, func() tea.Msg { return errorMsg("Copy failed: " + changeErrorDetail(msg.err)) }
		}

		cacheFailed := false
		if msg.destination != nil {
			if err := m.cache.Update(destinationEntry(msg.destination)); err != nil {
				cacheFailed = true
			}
		}

		if msg.partial {
			text := fmt.Sprintf("Copy incomplete: %s was created, but: %s", msg.target, changeErrorDetail(msg.err))
			return m, tea.Batch(m.loadEntries, func() tea.Msg { return errorMsg(text) })
		}

		// Reload entries from cache
		status := fmt.Sprintf("Copied %s to %s", msg.source, msg.target)
		if cacheFailed {
			status += " (remote write succeeded; cache refresh needed)"
		}
		return m, tea.Batch(
			m.loadEntries,
			func() tea.Msg {
				return statusMsg(status)
			},
		)

	case labelCompleteMsg:
		if msg.err != nil {
			return m, func() tea.Msg {
				return errorMsg(fmt.Sprintf("Label %s failed: %s", msg.action, errorDetail(msg.err)))
			}
		}

		// Refresh history to show updated labels
		m.state.StatusMessage = fmt.Sprintf("Label '%s' %s v%d", msg.label, labelActionPhrases[msg.action], msg.version)

		// Trigger history refresh
		return m, m.refreshHistory()

	case tagCompleteMsg:
		if msg.err != nil {
			return m, func() tea.Msg {
				return errorMsg(fmt.Sprintf("Tag %s failed: %s", msg.action, errorDetail(msg.err)))
			}
		}

		// Refresh tags on the entry
		m.state.StatusMessage = fmt.Sprintf("Tag '%s' %s", msg.key, tagActionPhrases[msg.action])
		return m, tea.Batch(
			m.refreshTags(),
			tea.Tick(3*time.Second, func(t time.Time) tea.Msg {
				return clearStatusMsg{}
			}),
		)

	case tagsRefreshMsg:
		var cmd tea.Cmd
		if msg.generation == m.state.DescribeGeneration && msg.name == m.state.DescribeParamName && m.state.DescribeEntry != nil {
			m.state.DescribeEntry.Tags = msg.tags
			for i := range m.state.Entries {
				if m.state.Entries[i].Name == msg.name {
					m.state.Entries[i].Tags = msg.tags
				}
			}
			if entry, ok := m.cache.Get(msg.name); ok {
				entry.Tags, entry.TagsComplete, entry.TagsError, entry.TagsFetchedAt = msg.tags, true, "", time.Now()
				if err := m.cache.Update(*entry); err != nil {
					cmd = func() tea.Msg {
						return errorMsg("Tags updated remotely but cache update failed: " + err.Error())
					}
				}
			}
			m.filterEntries()
		}
		return m, cmd

	case historyRefreshMsg:
		if msg.generation != m.state.DescribeGeneration || msg.name != m.state.DescribeParamName || m.state.Mode != ViewModeDescribe {
			return m, nil
		}
		// Save the version the user was viewing before refresh
		var previousVersion int64
		if m.state.HistoryIndex >= 0 && m.state.HistoryIndex < len(m.state.DescribeHistory) {
			previousVersion = m.state.DescribeHistory[m.state.HistoryIndex].Version
		}

		// Preserve previously loaded (decrypted) values
		oldValues := make(map[int64]HistoryEntry, len(m.state.DescribeHistory))
		for _, h := range m.state.DescribeHistory {
			if h.ValueLoaded {
				oldValues[h.Version] = h
			}
		}

		newHistory := convertHistory(msg.history)

		// Reverse to show newest first (matching loadDescribe behavior)
		for i, j := 0, len(newHistory)-1; i < j; i, j = i+1, j-1 {
			newHistory[i], newHistory[j] = newHistory[j], newHistory[i]
		}

		// Merge old decrypted values into new history
		for i := range newHistory {
			if old, ok := oldValues[newHistory[i].Version]; ok {
				newHistory[i].Value = old.Value
				newHistory[i].ValueLoaded = old.ValueLoaded
			}
		}

		m.state.DescribeHistory = newHistory

		// Preserve the user's selected version position
		if len(newHistory) > 0 {
			found := false
			for i, h := range newHistory {
				if h.Version == previousVersion {
					m.state.HistoryIndex = i
					found = true
					break
				}
			}
			if !found && m.state.HistoryIndex >= len(newHistory) {
				m.state.HistoryIndex = len(newHistory) - 1
			}
		} else {
			m.state.HistoryIndex = 0
		}

		// Adjust scroll offset to keep selection visible
		if m.state.HistoryIndex < m.state.HistoryScrollOffset {
			m.state.HistoryScrollOffset = m.state.HistoryIndex
		}

		// Update displayed value to match current selection
		m.syncDescribeValue()

		return m, tea.Tick(2*time.Second, func(t time.Time) tea.Msg {
			return clearStatusMsg{}
		})
	}

	return m, nil
}

// handleKeyPress handles keyboard input
func (m Model) handleKeyPress(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Handle confirmation dialog first
	if m.state.Confirm.Active {
		return m.handleConfirmKeys(msg)
	}

	// Text dialogs take every key except ctrl+c, so that q can be typed.
	if m.state.Mode == ViewModeDescribe && (m.state.LabelInputActive || m.state.TagInputActive) && msg.String() != "ctrl+c" {
		return m.handleDescribeKeys(msg)
	}

	// Global keys
	switch msg.String() {
	case "ctrl+c", "q":
		if m.state.Mode == ViewModeDescribe {
			m.closeDescribe()
			return m, nil
		}
		if m.refreshCancel != nil {
			m.refreshCancel()
			m.refreshCancel = nil
		}
		m.quitting = true
		return m, tea.Quit
	}

	// Mode-specific handling
	switch m.state.Mode {
	case ViewModeList, ViewModeTree:
		return m.handleBrowseKeys(msg)
	case ViewModeDescribe:
		return m.handleDescribeKeys(msg)
	}

	return m, nil
}

// handleBrowseKeys handles keys in browse view
func (m Model) handleBrowseKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "/":
		m.state.SearchActive = true
		m.state.CurrentSuggestion = ""
		m.state.SuggestionAlternatives = nil
		m.state.SuggestionIndex = -1
		if m.config.SearchSlashPrefix {
			m.searchInput.SetValue("/")
			m.state.SearchQuery = "/"
			m.updatePathSuggestions()
		}
		m.searchInput.Focus()
		return m, textinput.Blink

	case "up", "k":
		if m.state.SelectedIndex > 0 {
			m.state.SelectedIndex--
			m.adjustScroll()
		}
		return m, nil

	case "down", "j":
		if m.state.SelectedIndex < m.visibleItemCount()-1 {
			m.state.SelectedIndex++
			m.adjustScroll()
		}
		return m, nil

	case "pgup", "left":
		m.state.SelectedIndex -= m.visibleRows()
		if m.state.SelectedIndex < 0 {
			m.state.SelectedIndex = 0
		}
		m.adjustScroll()
		return m, nil

	case "pgdown", "right":
		m.state.SelectedIndex += m.visibleRows()
		if m.state.SelectedIndex >= m.visibleItemCount() {
			m.state.SelectedIndex = m.visibleItemCount() - 1
		}
		if m.state.SelectedIndex < 0 {
			m.state.SelectedIndex = 0
		}
		m.adjustScroll()
		return m, nil

	case "home":
		m.state.SelectedIndex = 0
		m.adjustScroll()
		return m, nil

	case "end":
		m.state.SelectedIndex = m.visibleItemCount() - 1
		if m.state.SelectedIndex < 0 {
			m.state.SelectedIndex = 0
		}
		m.adjustScroll()
		return m, nil

	case "t":
		// Toggle tree/list view
		switch m.state.Mode {
		case ViewModeList:
			m.state.Mode = ViewModeTree
			m.buildTree()
		case ViewModeTree:
			m.state.Mode = ViewModeList
		}
		// Update PreviousMode when in browse mode (not describe)
		m.state.PreviousMode = m.state.Mode
		return m, nil

	case "r":
		// Manual refresh cache
		return m, func() tea.Msg { return backgroundRefreshStartMsg{} }

	case "s":
		// Cycle through sort options: name -> modified -> version -> name
		switch m.state.SortType {
		case SortByName:
			m.state.SortType = SortByModified
			m.state.SortAscending = false // modified defaults newest-first
		case SortByModified:
			m.state.SortType = SortByVersion
			m.state.SortAscending = false // version defaults highest-first
		case SortByVersion:
			m.state.SortType = SortByName
			m.state.SortAscending = true // name defaults A-Z
		}
		m.sortEntries()
		return m, nil

	case "S":
		// Toggle sort direction
		m.state.SortAscending = !m.state.SortAscending
		m.sortEntries()
		return m, nil

	case "f":
		if !m.hasTypeFilter() {
			return m, func() tea.Msg { return statusMsg("Type filter is not available for Secrets Manager") }
		}
		// Cycle through type filters: All -> SecureString -> String -> StringList -> All
		switch m.state.FilterType {
		case FilterAll:
			m.state.FilterType = FilterSecureString
		case FilterSecureString:
			m.state.FilterType = FilterString
		case FilterString:
			m.state.FilterType = FilterStringList
		case FilterStringList:
			m.state.FilterType = FilterAll
		}
		m.filterEntries()
		return m, nil

	case " ":
		// Toggle expand/collapse in tree view
		if m.state.Mode == ViewModeTree && len(m.state.TreeNodes) > 0 {
			if m.state.SelectedIndex < len(m.state.TreeNodes) {
				node := &m.state.TreeNodes[m.state.SelectedIndex]
				if node.IsDir {
					m.state.ExpandedPaths[node.Path] = !m.state.ExpandedPaths[node.Path]
					m.buildTree()
				}
			}
		}
		return m, nil

	case "d", "enter":
		// Describe selected item
		entry := m.getSelectedEntry()
		if entry != nil {
			// Trim whitespace from parameter name in case of encoding issues
			paramName := strings.TrimSpace(entry.Name)
			if paramName == "" {
				return m, func() tea.Msg {
					return errorMsg("Invalid parameter name")
				}
			}
			m.state.DescribeEntry = entry
			m.state.DescribeGeneration++
			m.state.DescribeParamName = paramName
			m.state.DescribeLoading = true
			m.state.DescribeValue = ""
			m.state.DescribeValueLoaded = false
			m.state.DescribeValueLoading = false
			m.state.DescribeBinary = false
			m.state.DescribeHistory = nil
			m.state.HistoryIndex = 0
			m.state.HistoryScrollOffset = 0
			m.state.ValueScrollOffset = 0
			m.state.ValueHorizontalScroll = 0
			m.state.PreviousMode = m.state.Mode // Store current mode to restore later
			m.state.Mode = ViewModeDescribe
			// Use config to determine if value should be masked by default
			m.state.DescribeMasked = !m.config.DecryptByDefault
			return m, m.loadDescribe(paramName, m.state.DescribeGeneration)
		}
		return m, nil

	case "c":
		// Copy secret value
		entry := m.getSelectedEntry()
		if entry != nil {
			return m, m.copySecret(entry.Name)
		}
		return m, nil

	case "e":
		// Edit
		entry := m.getSelectedEntry()
		if entry != nil {
			return m, m.editSecret(entry.Name)
		}
		return m, nil

	case "delete":
		// Delete (requires confirmation)
		entry := m.getSelectedEntry()
		if entry != nil {
			return m, m.initiateDelete(entry.Name)
		}
		return m, nil

	case "m":
		// Move/rename
		entry := m.getSelectedEntry()
		if entry != nil {
			m.state.Confirm = ConfirmState{
				Active: true,
				Action: "move",
				Target: entry.Name,
			}
		}
		return m, nil

	case "p":
		// Copy
		entry := m.getSelectedEntry()
		if entry != nil {
			m.state.Confirm = ConfirmState{
				Active: true,
				Action: "copy",
				Target: entry.Name,
			}
		}
		return m, nil
	}

	return m, nil
}

// hasTypeFilter reports whether entries can be filtered by type. All Secrets
// Manager entries share one type, which is not among the SSM filter types.
func (m Model) hasTypeFilter() bool {
	return m.client == nil || m.client.GetBackend() != "secretsmanager"
}

// browseMode returns the view that SelectedIndex and ScrollOffset refer to: the
// current one, or the one that the describe view returns to.
func (m *Model) browseMode() ViewMode {
	if m.state.Mode == ViewModeDescribe {
		return m.state.PreviousMode
	}
	return m.state.Mode
}

// getSelectedEntry returns the selected entry based on current view mode
func (m *Model) getSelectedEntry() *cache.CacheEntry {
	if m.browseMode() == ViewModeTree {
		// In tree view, get from TreeNodes
		if m.state.SelectedIndex >= 0 && m.state.SelectedIndex < len(m.state.TreeNodes) {
			node := m.state.TreeNodes[m.state.SelectedIndex]
			// Only return entry if it's not a directory
			if !node.IsDir && node.Entry != nil {
				return node.Entry
			}
		}
		return nil
	}

	// In list view, get from FilteredItems
	if m.state.SelectedIndex >= 0 && m.state.SelectedIndex < len(m.state.FilteredItems) {
		entry := m.state.FilteredItems[m.state.SelectedIndex]
		return &entry
	}
	return nil
}

func (m *Model) visibleItemCount() int {
	if m.browseMode() == ViewModeTree {
		return len(m.state.TreeNodes)
	}
	return len(m.state.FilteredItems)
}

// closeDescribe returns to the previous view and discards all describe state,
// including any open label or tag dialog.
func (m *Model) closeDescribe() {
	m.state.DescribeGeneration++
	m.state.DescribeLoading = false
	m.state.DescribeParamName = ""
	m.state.DescribeValue = ""
	m.state.DescribeValueLoaded = false
	m.state.DescribeValueLoading = false
	m.state.DescribeBinary = false
	m.state.DescribeHistory = nil
	m.state.DescribeEntry = nil
	m.state.HistoryScrollOffset = 0
	m.state.ValueScrollOffset = 0
	m.state.ValueHorizontalScroll = 0
	m.state.LabelInputActive = false
	m.state.LabelInput = ""
	m.state.LabelError = ""
	m.state.TagInputActive = false
	m.state.TagInput = ""
	m.state.TagError = ""
	m.state.Mode = m.state.PreviousMode
}

// handleDescribeKeys handles keys in describe view
func (m Model) handleDescribeKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	// Handle label input mode first
	if m.state.LabelInputActive {
		return m.handleLabelInput(msg)
	}
	// Handle tag input mode
	if m.state.TagInputActive {
		return m.handleTagInput(msg)
	}

	switch msg.String() {
	case "esc":
		m.closeDescribe()
		return m, nil

	case "x":
		// Toggle masked/unmasked
		m.state.DescribeMasked = !m.state.DescribeMasked
		if !m.state.DescribeMasked && !m.state.DescribeValueLoaded {
			return m.updateSelectedVersion()
		}
		return m, nil

	case "w":
		// Toggle line wrapping
		m.state.ValueLineWrap = !m.state.ValueLineWrap
		m.state.ValueHorizontalScroll = 0 // Reset horizontal scroll when toggling wrap
		return m, nil

	case "c":
		// Copy value
		if m.state.DescribeBinary {
			return m, func() tea.Msg { return errorMsg("SecretBinary values cannot be copied") }
		}
		if m.state.DescribeLoading {
			return m, nil
		}
		if m.state.DescribeValueLoaded {
			return m, m.copyValue(m.state.DescribeValue)
		}
		return m, m.fetchSelectedForCopy()

	case "C":
		// Copy parameter name/path
		if !m.state.DescribeLoading && m.state.DescribeParamName != "" {
			return m, m.copyValue(m.state.DescribeParamName)
		}
		return m, nil

	case "e":
		// Edit parameter
		if !m.state.DescribeLoading && m.state.DescribeParamName != "" {
			return m, m.editSecret(m.state.DescribeParamName)
		}
		return m, nil

	case "tab":
		if len(m.state.DescribeHistory) == 0 {
			return m, nil
		}
		// Navigate to older version (increase index), loop to beginning
		if m.state.HistoryIndex < len(m.state.DescribeHistory)-1 {
			m.state.HistoryIndex++
		} else {
			m.state.HistoryIndex = 0
		}
		// Update value and trigger lazy load if needed
		return m.updateSelectedVersion()

	case "shift+tab":
		if len(m.state.DescribeHistory) == 0 {
			return m, nil
		}
		// Navigate to newer version (decrease index), loop to end
		if m.state.HistoryIndex > 0 {
			m.state.HistoryIndex--
		} else {
			m.state.HistoryIndex = len(m.state.DescribeHistory) - 1
		}
		// Update value and trigger lazy load if needed
		return m.updateSelectedVersion()

	case "g":
		// Jump to latest version (go to latest)
		if m.state.HistoryIndex != 0 {
			m.state.HistoryIndex = 0
			// Update value and trigger lazy load if needed
			return m.updateSelectedVersion()
		}
		return m, nil

	case "up":
		// Scroll value up
		if m.state.ValueScrollOffset > 0 {
			m.state.ValueScrollOffset--
		}
		return m, nil

	case "down":
		// Scroll value down
		m.state.ValueScrollOffset++
		return m, nil

	case "left":
		// Scroll horizontally left
		if !m.state.ValueLineWrap && m.state.ValueHorizontalScroll > 0 {
			m.state.ValueHorizontalScroll--
		}
		return m, nil

	case "right":
		// Scroll horizontally right
		if !m.state.ValueLineWrap {
			m.state.ValueHorizontalScroll++
		}
		return m, nil

	case "a":
		// Add label to current version
		if len(m.state.DescribeHistory) > 0 {
			m.state.LabelInputActive = true
			m.state.LabelAction = "add"
			m.state.LabelInput = ""
			m.state.LabelError = ""
			m.state.LabelSuggestions = util.SuggestLabels()
			m.state.LabelSuggestionIndex = -1
		}
		return m, nil

	case "r":
		// Remove label from current version
		if len(m.state.DescribeHistory) > 0 && m.state.HistoryIndex < len(m.state.DescribeHistory) {
			entry := m.state.DescribeHistory[m.state.HistoryIndex]
			if len(entry.Labels) > 0 {
				m.state.LabelInputActive = true
				m.state.LabelAction = "remove"
				m.state.LabelInput = ""
				m.state.LabelError = ""
				m.state.LabelSuggestions = entry.Labels // Show only labels on this version
				m.state.LabelSuggestionIndex = 0        // Pre-select first
			} else {
				return m, func() tea.Msg { return errorMsg("No labels on this version") }
			}
		}
		return m, nil

	case "m":
		// Move label to current version
		if len(m.state.DescribeHistory) > 0 {
			// Collect all unique labels from all versions
			seen := make(map[string]bool)
			var allLabels []string
			for _, h := range m.state.DescribeHistory {
				for _, l := range h.Labels {
					if !seen[l] {
						allLabels = append(allLabels, l)
						seen[l] = true
					}
				}
			}
			if len(allLabels) > 0 {
				m.state.LabelInputActive = true
				m.state.LabelAction = "move"
				m.state.LabelInput = ""
				m.state.LabelError = ""
				m.state.LabelSuggestions = allLabels
				m.state.LabelSuggestionIndex = 0
			} else {
				return m, func() tea.Msg { return errorMsg("No labels to move") }
			}
		}
		return m, nil

	case "T":
		// Add tag to parameter
		if m.state.DescribeEntry != nil {
			m.state.TagInputActive = true
			m.state.TagAction = "add"
			m.state.TagInput = ""
			m.state.TagError = ""
			m.state.TagSuggestions = nil
			m.state.TagSuggestionIndex = -1
		}
		return m, nil

	case "D":
		// Remove tag from parameter
		if m.state.DescribeEntry != nil && len(m.state.DescribeEntry.Tags) > 0 {
			var keys []string
			for k := range m.state.DescribeEntry.Tags {
				keys = append(keys, k)
			}
			m.state.TagInputActive = true
			m.state.TagAction = "remove"
			m.state.TagInput = ""
			m.state.TagError = ""
			m.state.TagSuggestions = keys
			m.state.TagSuggestionIndex = 0
		} else {
			return m, func() tea.Msg { return errorMsg("No tags on this parameter") }
		}
		return m, nil

	case "pgup":
		// Scroll value up by page
		m.state.ValueScrollOffset -= 10
		if m.state.ValueScrollOffset < 0 {
			m.state.ValueScrollOffset = 0
		}
		return m, nil

	case "pgdown":
		// Scroll value down by page
		m.state.ValueScrollOffset += 10
		return m, nil
	}

	return m, nil
}

// syncDescribeValue mirrors the selected history entry into the displayed
// value. Values that have not been decrypted are never exposed.
func (m *Model) syncDescribeValue() {
	if m.state.HistoryIndex < 0 || m.state.HistoryIndex >= len(m.state.DescribeHistory) {
		return
	}
	entry := m.state.DescribeHistory[m.state.HistoryIndex]
	m.state.DescribeValueLoaded = entry.ValueLoaded
	m.state.DescribeValue = ""
	if entry.ValueLoaded {
		m.state.DescribeValue = entry.Value
		m.state.DescribeValueLoading = false
	}
}

// updateSelectedVersion updates the displayed value and triggers lazy loading if needed
func (m Model) updateSelectedVersion() (tea.Model, tea.Cmd) {
	if m.state.HistoryIndex < 0 || m.state.HistoryIndex >= len(m.state.DescribeHistory) {
		return m, nil
	}

	entry := &m.state.DescribeHistory[m.state.HistoryIndex]

	// Adjust scroll to keep selection visible
	if m.state.HistoryIndex < m.state.HistoryScrollOffset {
		m.state.HistoryScrollOffset = m.state.HistoryIndex
	}
	maxVisible := 10 // Should match the rendering logic
	if m.state.HistoryIndex >= m.state.HistoryScrollOffset+maxVisible {
		m.state.HistoryScrollOffset = m.state.HistoryIndex - maxVisible + 1
	}

	// Reset value scroll when changing versions
	m.state.ValueScrollOffset = 0

	m.syncDescribeValue()
	if entry.ValueLoaded {
		return m, nil
	}

	// Value not loaded, show loading message and trigger fetch
	m.state.DescribeValueLoading = true
	return m, m.loadVersionValue(m.state.DescribeParamName, entry.Version)
}

// updatePathSuggestions updates path-based suggestions for autocomplete
func (m *Model) updatePathSuggestions() {
	query := m.state.SearchQuery

	// Clear suggestions if query is empty
	if query == "" {
		m.state.CurrentSuggestion = ""
		m.state.SuggestionAlternatives = nil
		m.state.SuggestionIndex = -1
		return
	}

	// Find all unique path segments that start with the query
	segmentMap := make(map[string]bool)

	for _, e := range m.state.Entries {
		// Check if this entry starts with the query
		if strings.HasPrefix(e.Name, query) {
			// Find the next segment after the query
			remaining := e.Name[len(query):]

			// If query ends with /, find next segment
			// If query doesn't end with /, complete current segment up to next /
			var nextSegment string
			if strings.HasSuffix(query, "/") {
				// Find next slash
				slashIdx := strings.Index(remaining, "/")
				if slashIdx > 0 {
					nextSegment = query + remaining[:slashIdx+1]
				} else if remaining != "" {
					// No more slashes, this is the final segment
					nextSegment = e.Name
				}
			} else {
				// Complete current segment
				slashIdx := strings.Index(remaining, "/")
				if slashIdx >= 0 {
					nextSegment = query + remaining[:slashIdx+1]
				} else {
					// No slash found, suggest the full name
					nextSegment = e.Name
				}
			}

			if nextSegment != "" && nextSegment != query {
				segmentMap[nextSegment] = true
			}
		}
	}

	alternatives := slices.Sorted(maps.Keys(segmentMap))
	m.state.SuggestionAlternatives = alternatives

	if len(alternatives) > 0 {
		// Set to first alternative or maintain current index if valid
		if m.state.SuggestionIndex < 0 || m.state.SuggestionIndex >= len(alternatives) {
			m.state.SuggestionIndex = 0
		}
		m.state.CurrentSuggestion = alternatives[m.state.SuggestionIndex]
	} else {
		m.state.CurrentSuggestion = ""
		m.state.SuggestionIndex = -1
	}
}

// reloadEntries replaces the entries with the cached ones, and keeps the
// selection and the scroll position.
func (m *Model) reloadEntries() {
	m.state.Entries = m.cache.GetAll()
	m.state.CacheAge = m.cache.GetAge()
	scrollOffset := m.state.ScrollOffset
	m.filterEntries()
	m.state.ScrollOffset = scrollOffset
	m.adjustScroll()

	// The describe view can have been opened before the tags were known.
	if m.state.DescribeEntry != nil {
		for _, e := range m.state.Entries {
			if e.Name == m.state.DescribeEntry.Name {
				m.state.DescribeEntry.Tags = e.Tags
				break
			}
		}
	}
}

// filterEntries filters and sorts entries based on search query, type filter, and sort order
func (m *Model) filterEntries() {
	selectedName := ""
	if entry := m.getSelectedEntry(); entry != nil {
		selectedName = entry.Name
	}
	// Always a new slice, so that sorting never reorders Entries.
	filtered := make([]cache.CacheEntry, 0, len(m.state.Entries))
	for _, e := range m.state.Entries {
		// Apply search filter
		if m.state.SearchQuery != "" && !matchSearch(m.state.SearchQuery, e.Name) {
			continue
		}
		// Apply type filter
		if m.state.FilterType != FilterAll && e.Type != m.state.FilterType.String() {
			continue
		}
		filtered = append(filtered, e)
	}
	m.state.FilteredItems = filtered
	if m.state.SearchQuery != "" || m.state.FilterType != FilterAll {
		m.state.ScrollOffset = 0 // Reset scroll to top when filtering
	}

	// Apply sorting
	m.sortFilteredItems()
	if m.state.Mode != ViewModeList {
		// Switching from the list to the tree builds it on demand.
		m.buildTree()
	}
	if selectedName != "" {
		if m.browseMode() == ViewModeTree {
			for i, n := range m.state.TreeNodes {
				if !n.IsDir && n.Path == selectedName {
					m.state.SelectedIndex = i
					break
				}
			}
		} else {
			for i := range m.state.FilteredItems {
				if m.state.FilteredItems[i].Name == selectedName {
					m.state.SelectedIndex = i
					break
				}
			}
		}
	}

	// Also resets a selection that is out of bounds
	m.adjustScroll()
}

// sortEntries sorts FilteredItems based on the current sort type and direction
func (m *Model) sortEntries() {
	m.sortFilteredItems()
	if m.state.Mode == ViewModeTree {
		// Tree nodes point into FilteredItems.
		m.buildTree()
	}
}

// sortFilteredItems orders FilteredItems. Equal modification dates and
// versions are ordered by name, whatever the sort direction. Names are unique,
// so the order is total and does not need a stable sort.
func (m *Model) sortFilteredItems() {
	var compare func(a, b cache.CacheEntry) int
	switch m.state.SortType {
	case SortByModified:
		compare = func(a, b cache.CacheEntry) int { return a.LastModifiedDate.Compare(b.LastModifiedDate) }
	case SortByVersion:
		compare = func(a, b cache.CacheEntry) int { return cmp.Compare(a.Version, b.Version) }
	default:
		compare = func(a, b cache.CacheEntry) int { return strings.Compare(a.Name, b.Name) }
	}
	slices.SortFunc(m.state.FilteredItems, func(a, b cache.CacheEntry) int {
		order := compare(a, b)
		if !m.state.SortAscending {
			order = -order
		}
		return cmp.Or(order, strings.Compare(a.Name, b.Name))
	})
}

// getSortLabel returns a human-readable label for the current sort type
func (m *Model) getSortLabel() string {
	switch m.state.SortType {
	case SortByName:
		return "name"
	case SortByModified:
		return "modified"
	case SortByVersion:
		return "version"
	default:
		return "unknown"
	}
}

// sortIndicator returns ▲ or ▼ for the active sort column, empty for others
func (m Model) sortIndicator(col SortType) string {
	if m.state.SortType != col {
		return ""
	}
	if m.state.SortAscending {
		return " ▲"
	}
	return " ▼"
}

// matchSearch checks if name matches search query
func matchSearch(query, name string) bool {
	query = strings.ToLower(query)
	name = strings.ToLower(name)

	// Handle glob patterns
	if strings.HasSuffix(query, "/*") {
		prefix := strings.TrimSuffix(query, "/*")
		return strings.HasPrefix(name, prefix+"/") || name == prefix
	}
	if strings.HasSuffix(query, "*") {
		prefix := strings.TrimSuffix(query, "*")
		return strings.HasPrefix(name, prefix)
	}
	if strings.HasPrefix(query, "*") {
		suffix := strings.TrimPrefix(query, "*")
		return strings.HasSuffix(name, suffix)
	}

	// Simple contains
	return strings.Contains(name, query)
}

// adjustScroll adjusts scroll offset to keep selection visible
func (m *Model) adjustScroll() {
	count := m.visibleItemCount()
	if count == 0 {
		m.state.SelectedIndex, m.state.ScrollOffset = 0, 0
		return
	}
	if m.state.SelectedIndex < 0 {
		m.state.SelectedIndex = 0
	}
	if m.state.SelectedIndex >= count {
		m.state.SelectedIndex = count - 1
	}
	if m.state.ScrollOffset < 0 {
		m.state.ScrollOffset = 0
	}
	visible := m.visibleRows()
	if m.state.SelectedIndex < m.state.ScrollOffset {
		m.state.ScrollOffset = m.state.SelectedIndex
	}
	if m.state.SelectedIndex >= m.state.ScrollOffset+visible {
		m.state.ScrollOffset = m.state.SelectedIndex - visible + 1
	}
}

// visibleRows returns number of visible rows
func (m *Model) visibleRows() int {
	// Subtract: title(1) + search(1) + header(1) + separator(1) + footer(1) + status(1) + help(1) = 7 lines
	rows := m.state.Height - 7 - m.extraErrorLines()
	return max(1, rows)
}

// buildTree builds tree structure from entries
func (m *Model) buildTree() {
	m.state.TreeNodes = buildTreeNodes(m.state.FilteredItems, m.state.ExpandedPaths)
	m.adjustScroll()
}

// loadDescribe loads describe data for a parameter
func (m Model) loadDescribe(name string, generation uint64) tea.Cmd {
	failed := func(text string) tea.Msg {
		return describeLoadFailedMsg{name: name, generation: generation, text: text}
	}
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Validate parameter name
		if name == "" {
			return failed("Invalid parameter name")
		}

		// Values are explicitly requested only for the current version. History
		// begins as metadata, and an undecrypted value is dropped, so ciphertext
		// can never be displayed as plaintext.
		decrypt := m.config != nil && m.config.DecryptByDefault
		param, err := m.client.GetParameter(ctx, name, decrypt)
		if err != nil {
			return failed("Load failed: " + errorDetail(err))
		}

		loaded := decrypt || param.Type == "String" || param.Type == "StringList"
		value := ""
		if loaded {
			value = param.Value
		}

		var historyEntries []HistoryEntry

		allVersions, err := m.client.GetParameterHistory(ctx, name, 50, false)
		if err != nil || len(allVersions) == 0 {
			return describeLoadedMsg{name: name, generation: generation, value: value, loaded: loaded, binary: param.Binary, history: []HistoryEntry{{Version: param.Version, Value: value, Modified: param.LastModifiedDate.Format(time.RFC3339), ValueLoaded: loaded}}}
		}
		for _, h := range allVersions {
			historyEntries = append(historyEntries, HistoryEntry{Version: h.Version, Modified: h.LastModifiedDate.Format(time.RFC3339), Labels: h.Labels})
		}

		// The newest history record is the selected value. Mark precisely that
		// version loaded; service ordering is normalized below.
		sort.Slice(historyEntries, func(i, j int) bool { return historyEntries[i].Version > historyEntries[j].Version })
		for i := range historyEntries {
			if loaded && historyEntries[i].Version == param.Version {
				historyEntries[i].Value, historyEntries[i].ValueLoaded = value, true
				break
			}
		}
		// A version written between the two reads is selected but not loaded.
		return describeLoadedMsg{name: name, generation: generation,
			value: historyEntries[0].Value, loaded: historyEntries[0].ValueLoaded, binary: param.Binary,
			history: historyEntries,
		}
	}
}

// copySecret copies secret value to clipboard
func (m Model) copySecret(name string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		param, err := m.client.GetParameter(ctx, name, true)
		if err != nil {
			return errorMsg("Copy failed: " + errorDetail(err))
		}
		if param.Binary {
			return errorMsg("SecretBinary values are displayed as base64 and cannot be copied")
		}

		msg, err := m.clipboard.CopyWithMessage(param.Value)
		if err != nil {
			return errorMsg("Failed to copy: " + err.Error())
		}

		return statusMsg(msg)
	}
}

// getVersionPlaintext reads the decrypted value of one version. Secrets Manager
// has no numbered versions, so its current value is read instead.
func (m Model) getVersionPlaintext(ctx context.Context, name string, version int64) (*aws.Parameter, error) {
	if m.client.GetBackend() == "secretsmanager" {
		return m.client.GetParameter(ctx, name, true)
	}
	return m.client.GetParameterByVersion(ctx, name, version, true)
}

// fetchSelectedForCopy decrypts the selected version so it can be copied
// without revealing it in the view. Without history, because the describe load
// failed, it copies the current version.
func (m Model) fetchSelectedForCopy() tea.Cmd {
	if m.state.HistoryIndex < 0 || m.state.HistoryIndex >= len(m.state.DescribeHistory) {
		return m.copySecret(m.state.DescribeParamName)
	}
	name, version := m.state.DescribeParamName, m.state.DescribeHistory[m.state.HistoryIndex].Version
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		param, err := m.getVersionPlaintext(ctx, name, version)
		if err != nil {
			return errorMsg("Copy failed: " + errorDetail(err))
		}
		if param.Binary {
			return errorMsg("SecretBinary values cannot be copied")
		}
		return copyValueReadyMsg{value: param.Value}
	}
}

// copyValue copies a value to clipboard
func (m Model) copyValue(value string) tea.Cmd {
	return func() tea.Msg {
		msg, err := m.clipboard.CopyWithMessage(value)
		if err != nil {
			return errorMsg("Failed to copy: " + err.Error())
		}
		return statusMsg(msg)
	}
}

// editSecret opens an editor to edit the parameter
func (m Model) editSecret(name string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		// Get current value
		param, err := m.client.GetParameter(ctx, name, true)
		if err != nil {
			return editPreparedMsg{err: err}
		}
		if param.Binary {
			return editPreparedMsg{err: fmt.Errorf("SecretBinary values cannot be opened in an editor")}
		}
		metadata, err := m.client.GetParameterMetadata(ctx, param.Name)
		if err != nil {
			return editPreparedMsg{err: fmt.Errorf("failed to read parameter protection metadata: %w", err)}
		}
		param.KMSKeyID, param.Description, param.Tier = metadata.KMSKeyID, metadata.Description, metadata.Tier
		param.AllowedPattern, param.Policies, param.DataType = metadata.AllowedPattern, metadata.Policies, metadata.DataType

		// Determine file extension based on content
		ext := ".txt"
		trimmedVal := strings.TrimSpace(param.Value)
		if strings.HasPrefix(trimmedVal, "{") {
			ext = ".json"
		} else if strings.HasPrefix(trimmedVal, "<") {
			ext = ".xml"
		}

		// Prepare a secure file. Update executes its process through Bubble Tea.
		editor := util.NewEditor(util.EditorConfig{})
		session, err := editor.Prepare(param.Value, ext)
		if err != nil {
			return editPreparedMsg{err: fmt.Errorf("editor error: %w", err)}
		}
		return editPreparedMsg{name: name, original: *param, session: session}
	}
}

// saveEdit writes an edited value as a new version, unless nothing changed.
func (m Model) saveEdit(name string, original aws.Parameter, edited string) tea.Msg {
	newValue := trimEditorNewline(original.Value, edited)
	if newValue == original.Value {
		return statusMsg("No changes made")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	current, err := m.client.GetParameter(ctx, name, false)
	if err != nil {
		return editCompleteMsg{err: fmt.Errorf("failed to check current version: %w", err)}
	}
	if current.Version != original.Version {
		return editCompleteMsg{err: fmt.Errorf("parameter changed from version %d to %d while editing; review and retry", original.Version, current.Version)}
	}
	output, err := m.client.PutParameter(ctx, &aws.PutParameterInput{Name: name, Value: newValue, Type: original.Type, Overwrite: true, KMSKeyID: original.KMSKeyID, Description: original.Description, Tier: original.Tier, AllowedPattern: original.AllowedPattern, Policies: original.Policies, DataType: original.DataType})
	if err != nil {
		return editCompleteMsg{err: fmt.Errorf("failed to update: %w", err)}
	}
	return editCompleteMsg{name: name, newValue: newValue, version: output.Version}
}

// trimEditorNewline removes the line terminator that editors add when saving.
// A value that already ended in a newline is returned exactly as edited.
func trimEditorNewline(original, edited string) string {
	if strings.HasSuffix(original, "\n") {
		return edited
	}
	if trimmed, ok := strings.CutSuffix(edited, "\r\n"); ok {
		return trimmed
	}
	return strings.TrimSuffix(edited, "\n")
}

// initiateDelete starts the delete confirmation flow
func (m *Model) initiateDelete(name string) tea.Cmd {
	m.state.Confirm = ConfirmState{
		Active:      true,
		Action:      "delete",
		Target:      name,
		ConfirmText: "delete me",
	}

	return nil
}

// deleteSecret performs the actual deletion
func (m Model) deleteSecret(name string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		err := m.client.DeleteParameter(ctx, name)
		if err != nil {
			return deleteCompleteMsg{name: name, err: err}
		}

		return deleteCompleteMsg{name: name}
	}
}

// writtenDestination returns the destination of a transfer, or nil if none was
// written. When it was written but could not be read back, it is described from
// the source: the UI never overwrites, so it is version 1 of a new parameter.
func writtenDestination(result aws.TransferResult, target string) *aws.Parameter {
	if result.Destination != nil || !result.DestinationWritten || result.Source == nil {
		return result.Destination
	}
	return &aws.Parameter{Name: target, Type: result.Source.Type, Version: 1, LastModifiedDate: time.Now()}
}

// destinationEntry converts a transfer destination to a cache entry. Nil tags
// are unknown rather than empty, and are left for the next refresh to fetch.
func destinationEntry(p *aws.Parameter) cache.CacheEntry {
	entry := cache.CacheEntry{Name: p.Name, Type: p.Type, Version: p.Version, LastModifiedDate: p.LastModifiedDate}
	if p.Tags != nil {
		entry.Tags, entry.TagsComplete, entry.TagsFetchedAt = p.Tags, true, time.Now()
	}
	return entry
}

// moveSecret moves/renames a parameter
func (m Model) moveSecret(source, target string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		result, err := m.client.Transfer(ctx, aws.TransferInput{Source: source, Destination: target, Move: true})
		return moveCompleteMsg{source: source, target: target, destination: writtenDestination(result, target), partial: result.DestinationWritten && !result.SourceDeleted, err: err}
	}
}

// copySecretAs copies a parameter to a new name
func (m Model) copySecretAs(source, target string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		result, err := m.client.Transfer(ctx, aws.TransferInput{Source: source, Destination: target})
		return copyCompleteMsg{source: source, target: target, destination: writtenDestination(result, target), partial: result.DestinationWritten && err != nil, err: err}
	}
}

// typedText returns the text a key message adds to a dialog input, or "" for
// keys that are not text. Pasted text arrives as one message with many runes;
// control characters such as a trailing newline are dropped from it.
func typedText(msg tea.KeyMsg) string {
	if (msg.Type != tea.KeyRunes && msg.Type != tea.KeySpace) || msg.Alt {
		return ""
	}
	return strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, string(msg.Runes))
}

// dropLastRune removes the last character of a dialog input.
func dropLastRune(s string) string {
	_, size := utf8.DecodeLastRuneInString(s)
	return s[:len(s)-size]
}

// handleConfirmKeys handles keyboard input during confirmation
func (m Model) handleConfirmKeys(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if text := typedText(msg); text != "" {
		m.state.Confirm.Input += text
		m.state.Confirm.ErrorMsg = ""
		return m, nil
	}

	switch msg.String() {
	case "esc", "ctrl+c":
		m.state.Confirm = ConfirmState{}
		return m, nil

	case "enter":
		// Handle different confirmation types
		switch m.state.Confirm.Action {
		case "delete":
			// For delete, check confirmation text
			if m.state.Confirm.Input == m.state.Confirm.ConfirmText {
				name := m.state.Confirm.Target
				m.state.Confirm = ConfirmState{}
				return m, m.deleteSecret(name)
			}
			m.state.Confirm.ErrorMsg = "Incorrect confirmation text"
			return m, nil
		case "move":
			// For move, target is the new name
			if m.state.Confirm.Input == "" {
				m.state.Confirm.ErrorMsg = "Target name cannot be empty"
				return m, nil
			}
			source := m.state.Confirm.Target
			target := m.state.Confirm.Input
			m.state.Confirm = ConfirmState{}
			return m, m.moveSecret(source, target)
		case "copy":
			// For copy, target is the new name
			if m.state.Confirm.Input == "" {
				m.state.Confirm.ErrorMsg = "Target name cannot be empty"
				return m, nil
			}
			source := m.state.Confirm.Target
			target := m.state.Confirm.Input
			m.state.Confirm = ConfirmState{}
			return m, m.copySecretAs(source, target)
		}
		return m, nil

	case "backspace":
		if len(m.state.Confirm.Input) > 0 {
			m.state.Confirm.Input = dropLastRune(m.state.Confirm.Input)
			m.state.Confirm.ErrorMsg = ""
		}
		return m, nil

	}

	return m, nil
}

// loadVersionValue decrypts one version. Other versions stay undecrypted until
// the user selects them.
func (m Model) loadVersionValue(paramName string, version int64) tea.Cmd {
	generation := m.state.DescribeGeneration
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		msg := versionValueLoadedMsg{name: paramName, generation: generation, version: version}
		param, err := m.getVersionPlaintext(ctx, paramName, version)
		if err != nil {
			msg.err = err
			return msg
		}
		msg.value = param.Value
		return msg
	}
}

// handleLabelInput handles input during label operations
func (m Model) handleLabelInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if text := typedText(msg); text != "" {
		m.state.LabelInput += text
		m.state.LabelSuggestionIndex = -1
		m.updateLabelSuggestions()

		// Real-time validation for add
		if m.state.LabelAction == "add" {
			if err := util.ValidateLabel(m.state.LabelInput); err != nil {
				m.state.LabelError = err.Error()
			} else {
				m.state.LabelError = ""
			}
		}
		return m, nil
	}

	switch msg.String() {
	case "esc":
		// Cancel label input
		m.state.LabelInputActive = false
		m.state.LabelInput = ""
		m.state.LabelError = ""
		return m, nil

	case "enter":
		// Submit label
		label := m.state.LabelInput
		if m.state.LabelSuggestionIndex >= 0 && m.state.LabelSuggestionIndex < len(m.state.LabelSuggestions) {
			label = m.state.LabelSuggestions[m.state.LabelSuggestionIndex]
		}

		if label == "" {
			m.state.LabelError = "Label cannot be empty"
			return m, nil
		}

		// Validate for add action
		if m.state.LabelAction == "add" {
			if err := util.ValidateLabel(label); err != nil {
				m.state.LabelError = err.Error()
				return m, nil
			}
		}

		// Bounds check before accessing history
		if m.state.HistoryIndex < 0 || m.state.HistoryIndex >= len(m.state.DescribeHistory) {
			m.state.LabelError = "No version selected"
			return m, nil
		}

		m.state.LabelInputActive = false
		entry := m.state.DescribeHistory[m.state.HistoryIndex]

		return m, m.executeLabelAction(m.state.LabelAction, label, entry.Version)

	case "tab", "down":
		// Next suggestion
		if len(m.state.LabelSuggestions) > 0 {
			m.state.LabelSuggestionIndex = (m.state.LabelSuggestionIndex + 1) % len(m.state.LabelSuggestions)
		}
		return m, nil

	case "shift+tab", "up":
		// Previous suggestion
		if len(m.state.LabelSuggestions) > 0 {
			m.state.LabelSuggestionIndex--
			if m.state.LabelSuggestionIndex < 0 {
				m.state.LabelSuggestionIndex = len(m.state.LabelSuggestions) - 1
			}
		}
		return m, nil

	case "backspace":
		if len(m.state.LabelInput) > 0 {
			m.state.LabelInput = dropLastRune(m.state.LabelInput)
			m.state.LabelSuggestionIndex = -1
			m.updateLabelSuggestions()
		}
		return m, nil

	}

	return m, nil
}

// updateLabelSuggestions filters suggestions based on current input
func (m *Model) updateLabelSuggestions() {
	if m.state.LabelInput == "" {
		if m.state.LabelAction == "add" {
			m.state.LabelSuggestions = util.SuggestLabels()
		}
		return
	}

	var filtered []string
	input := strings.ToLower(m.state.LabelInput)

	var source []string
	if m.state.LabelAction == "add" {
		source = util.SuggestLabels()
	} else {
		// For remove/move, use unique labels from history
		seen := make(map[string]bool)
		for _, h := range m.state.DescribeHistory {
			for _, l := range h.Labels {
				if !seen[l] {
					source = append(source, l)
					seen[l] = true
				}
			}
		}
	}

	for _, s := range source {
		if strings.Contains(strings.ToLower(s), input) {
			filtered = append(filtered, s)
		}
	}
	m.state.LabelSuggestions = filtered
}

// executeLabelAction performs the label operation
func (m Model) executeLabelAction(action, label string, version int64) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		paramName := m.state.DescribeParamName
		if paramName == "" {
			return labelCompleteMsg{action: action, err: fmt.Errorf("no parameter selected")}
		}

		switch action {
		case "add":
			input := &aws.LabelParameterInput{
				Name:    paramName,
				Version: version,
				Labels:  []string{label},
			}
			output, err := m.client.LabelParameterVersion(ctx, input)
			if err != nil {
				return labelCompleteMsg{action: action, err: err}
			}
			if len(output.InvalidLabels) > 0 {
				return labelCompleteMsg{
					action: action,
					err:    fmt.Errorf("invalid labels: %v", output.InvalidLabels),
				}
			}
			return labelCompleteMsg{action: action, label: label, version: version}

		case "remove":
			input := &aws.UnlabelParameterInput{
				Name:    paramName,
				Version: version,
				Labels:  []string{label},
			}
			err := m.client.UnlabelParameterVersion(ctx, input)
			if err != nil {
				return labelCompleteMsg{action: action, err: err}
			}
			return labelCompleteMsg{action: action, label: label, version: version}

		case "move":
			// Moving a label is just adding it to the new version
			// AWS automatically removes it from the old version
			input := &aws.LabelParameterInput{
				Name:    paramName,
				Version: version,
				Labels:  []string{label},
			}
			_, err := m.client.LabelParameterVersion(ctx, input)
			if err != nil {
				return labelCompleteMsg{action: action, err: err}
			}
			return labelCompleteMsg{action: action, label: label, version: version}
		}

		return labelCompleteMsg{action: action, err: fmt.Errorf("unknown action: %s", action)}
	}
}

// handleTagInput handles input during tag operations
func (m Model) handleTagInput(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if text := typedText(msg); text != "" {
		m.state.TagInput += text
		m.state.TagError = ""
		return m, nil
	}

	switch msg.String() {
	case "esc":
		m.state.TagInputActive = false
		m.state.TagInput = ""
		m.state.TagError = ""
		return m, nil

	case "enter":
		input := strings.TrimSpace(m.state.TagInput)
		if i := m.state.TagSuggestionIndex; m.state.TagInput == "" && i >= 0 && i < len(m.state.TagSuggestions) {
			input = m.state.TagSuggestions[i]
		}
		if input == "" {
			m.state.TagError = "Input cannot be empty"
			return m, nil
		}

		paramName := m.state.DescribeParamName
		if paramName == "" {
			m.state.TagError = "No parameter selected"
			return m, nil
		}

		m.state.TagInputActive = false
		m.state.TagInput = ""
		m.state.TagError = ""

		return m, m.executeTagAction(m.state.TagAction, input)

	case "tab":
		// Cycle through suggestions
		if len(m.state.TagSuggestions) > 0 {
			m.state.TagSuggestionIndex = (m.state.TagSuggestionIndex + 1) % len(m.state.TagSuggestions)
			m.state.TagInput = m.state.TagSuggestions[m.state.TagSuggestionIndex]
		}
		return m, nil

	case "backspace":
		if len(m.state.TagInput) > 0 {
			m.state.TagInput = dropLastRune(m.state.TagInput)
		}
		m.state.TagError = ""
		return m, nil

	}

	return m, nil
}

// executeTagAction performs the tag add/remove operation
func (m Model) executeTagAction(action, input string) tea.Cmd {
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		paramName := m.state.DescribeParamName
		if paramName == "" {
			return tagCompleteMsg{action: action, err: fmt.Errorf("no parameter selected")}
		}

		switch action {
		case "add":
			// Parse key=value
			parts := strings.SplitN(input, "=", 2)
			if len(parts) != 2 || parts[0] == "" {
				return tagCompleteMsg{action: action, err: fmt.Errorf("format must be key=value")}
			}
			key, value := strings.TrimSpace(parts[0]), strings.TrimSpace(parts[1])
			err := m.client.AddTagsToResource(ctx, paramName, map[string]string{key: value})
			if err != nil {
				return tagCompleteMsg{action: action, err: err}
			}
			return tagCompleteMsg{action: "add", key: key}

		case "remove":
			key := strings.TrimSpace(input)
			err := m.client.RemoveTagsFromResource(ctx, paramName, []string{key})
			if err != nil {
				return tagCompleteMsg{action: action, err: err}
			}
			return tagCompleteMsg{action: "remove", key: key}
		}

		return tagCompleteMsg{action: action, err: fmt.Errorf("unknown action: %s", action)}
	}
}

// refreshTags refreshes tags for the current parameter
func (m Model) refreshTags() tea.Cmd {
	name, generation := m.state.DescribeParamName, m.state.DescribeGeneration
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()

		tags, err := m.client.GetParameterTags(ctx, name)
		if err != nil {
			return errorMsg("Failed to refresh tags: " + errorDetail(err))
		}

		return tagsRefreshMsg{name: name, generation: generation, tags: tags}
	}
}

// refreshHistory refreshes the parameter history to show updated labels
func (m Model) refreshHistory() tea.Cmd {
	name, generation := m.state.DescribeParamName, m.state.DescribeGeneration
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()

		history, err := m.client.GetParameterHistory(ctx, name, 50, false)
		if err != nil {
			return errorMsg("Failed to refresh history: " + errorDetail(err))
		}

		return historyRefreshMsg{name: name, generation: generation, history: history}
	}
}

// convertHistory converts AWS history to UI history entries
func convertHistory(awsHistory []aws.ParameterHistory) []HistoryEntry {
	var entries []HistoryEntry
	for _, h := range awsHistory {
		entries = append(entries, HistoryEntry{
			Version: h.Version,
			// A metadata response may include ciphertext. Only an explicit
			// decrypted version read sets ValueLoaded.
			Value:       "",
			Modified:    h.LastModifiedDate.Format("2006-01-02 15:04"),
			ValueLoaded: false,
			Labels:      h.Labels,
		})
	}
	return entries
}

// View implements tea.Model
func (m Model) View() string {
	if !m.ready {
		return "Loading..."
	}

	if m.quitting {
		return ""
	}

	var view string
	switch m.state.Mode {
	case ViewModeDescribe:
		view = m.renderDescribeView()
	default:
		view = m.renderBrowseView()
	}

	// Overlay confirm dialog if active
	if m.state.Confirm.Active {
		dialog := m.renderConfirmDialog()
		// Center the dialog
		view = centerDialog(dialog, m.state.Width, m.state.Height)
	}

	// The terminal would cut off the top of a view that is too tall.
	if needed := lipgloss.Height(view); m.state.Height > 0 && needed > m.state.Height {
		return truncateLine(fmt.Sprintf("Terminal too small: clerk needs %d lines here", needed), m.state.Width)
	}
	return view
}
