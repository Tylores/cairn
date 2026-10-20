package tui

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"cairn/internal/engine"
	"cairn/internal/store"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// ViewMode selects between the two primary TUI workflows.
type ViewMode int

const (
	// ViewCairn is the brainstorm workflow (top Goal bar + Matching Stones preview list on left + Cairn Stack on right).
	ViewCairn ViewMode = iota
	// ViewDrop is the note capture and live deduplication workflow (top stone input + full-width Matching Stones preview list).
	ViewDrop
)

type focusPane int

const (
	paneMatches focusPane = iota
	paneCairn
)

type inputMode int

const (
	modeNormal inputMode = iota
	modeChisel
	modeSectionPrompt
	modeCarvePrompt
)

type debounceQueryMsg struct {
	seq int
}

type horizonResultMsg struct {
	seq  int
	hits []engine.ScoredHit
}

type sessionSavedMsg struct {
	err error
}

type editorFinishedMsg struct {
	tempPath     string
	isDrop       bool
	carveSlug    string
	consumedIDs  []string
	err          error
}

// Workbench is the Two-View (Drop & Cairn) Bubble Tea TUI model for Cairn.
type Workbench struct {
	store            *store.Store
	engine           *engine.Engine
	session          *store.Session
	hits             []engine.ScoredHit
	horizonCursor    int
	cairnCursor      int
	view             ViewMode
	activePane       focusPane
	mode             inputMode
	breadcrumbs      []string
	dropTetherID     string
	dropDraft        string
	lastQueriedInput string
	statusMsg        string
	debounceSeq      int
	width            int
	height           int

	chiselInput  textarea.Model
	sectionInput textinput.Model
	carveInput   textinput.Model
}

// Run launches the interactive Bubble Tea TUI in Cairn View for the specified trail.
func Run(st *store.Store, eng *engine.Engine, trailName string) error {
	return RunWithOptions(st, eng, trailName, ViewCairn, "")
}

// RunWithOptions launches the interactive Bubble Tea TUI in the specified initial ViewMode.
func RunWithOptions(st *store.Store, eng *engine.Engine, trailName string, initialView ViewMode, tetherID string) error {
	sess, err := st.LoadSession(trailName)
	if err != nil {
		return fmt.Errorf("load session: %w", err)
	}
	_, _ = st.WriteTrailFile(sess)

	chisel := textarea.New()
	chisel.SetHeight(3)
	chisel.ShowLineNumbers = false
	chisel.CharLimit = 0

	initMode := modeNormal
	status := fmt.Sprintf("Loaded Cairn %q (%d stacked items) — Ctrl+U to clear & start fresh", sess.Name, len(sess.Items))
	if initialView == ViewDrop {
		chisel.Placeholder = "Write your potential stone (use --- on its own line to cleave multiple; Ctrl+S to drop, Ctrl+U to clear, Esc to select existing match)..."
		chisel.SetValue("")
		chisel.Focus()
		initMode = modeChisel
		status = "Drop View: Draft a new stone (filters on Space / 4-char buffer) or Esc to edit an overlapping stone"
	} else {
		chisel.Placeholder = "Write your Cairn Goal to filter supporting stones (Ctrl+U to clear Goal & Cairn stack, Esc to browse & stack)..."
		chisel.SetValue(sess.ChiselText)
	}

	section := textinput.New()
	section.Placeholder = "Section header title (Enter to add ## Header, Esc to cancel)..."
	section.CharLimit = 120

	carve := textinput.New()
	carve.Placeholder = "Monolith slug (e.g. consensus-leases, Enter to draft in $EDITOR, Esc to cancel)..."
	carve.CharLimit = 80

	wb := &Workbench{
		store:            st,
		engine:           eng,
		session:          sess,
		view:             initialView,
		activePane:       paneMatches,
		mode:             initMode,
		dropTetherID:     strings.TrimSpace(tetherID),
		lastQueriedInput: chisel.Value(),
		chiselInput:      chisel,
		sectionInput:     section,
		carveInput:       carve,
		width:            120,
		height:           34,
		statusMsg:        status,
	}
	wb.hits = wb.computeHorizonHits()

	prog := tea.NewProgram(wb, tea.WithAltScreen())
	_, err = prog.Run()
	return err
}

// Init implements tea.Model.
func (w *Workbench) Init() tea.Cmd {
	if w.mode == modeChisel {
		return textarea.Blink
	}
	return nil
}

// Update implements tea.Model.
func (w *Workbench) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch m := msg.(type) {
	case tea.WindowSizeMsg:
		w.width = m.Width
		w.height = m.Height
		w.chiselInput.SetWidth(maxInt(40, w.width-8))
		cairnW := maxInt(24, (w.width*42)/100-6)
		w.sectionInput.Width = cairnW
		w.carveInput.Width = cairnW
		return w, nil

	case debounceQueryMsg:
		if m.seq == w.debounceSeq {
			w.lastQueriedInput = w.chiselInput.Value()
			return w, w.queryHorizonCmd(m.seq)
		}
		return w, nil

	case horizonResultMsg:
		if m.seq == w.debounceSeq {
			w.hits = m.hits
			if w.mode == modeChisel {
				w.horizonCursor = 0
				w.activePane = paneMatches
			} else if w.horizonCursor >= len(w.hits) {
				w.horizonCursor = maxInt(0, len(w.hits)-1)
			}
		}
		return w, nil

	case sessionSavedMsg:
		if m.err != nil {
			w.statusMsg = fmt.Sprintf("Save error: %v", m.err)
		}
		return w, nil

	case editorFinishedMsg:
		if m.carveSlug != "" && m.tempPath != "" {
			defer func() { _ = os.Remove(m.tempPath) }()
			if m.err == nil {
				if raw, err := os.ReadFile(m.tempPath); err == nil && strings.TrimSpace(string(raw)) != "" {
					monoID, err := w.store.CarveMonolith(m.carveSlug, string(raw), m.consumedIDs)
					if err != nil {
						w.statusMsg = fmt.Sprintf("Carve error: %v", err)
					} else {
						w.session.Items = nil
						w.session.ChiselText = ""
						w.chiselInput.SetValue("")
						w.lastQueriedInput = ""
						w.cairnCursor = 0
						w.debounceSeq++
						w.statusMsg = fmt.Sprintf("Carved %s and archived %d raw stone(s)!", monoID, len(m.consumedIDs))
						return w, tea.Batch(w.persistSessionCmd(), w.queryHorizonCmd(w.debounceSeq))
					}
				}
			}
		} else if m.isDrop && m.tempPath != "" {
			defer func() { _ = os.Remove(m.tempPath) }()
			if m.err == nil {
				if raw, err := os.ReadFile(m.tempPath); err == nil && strings.TrimSpace(string(raw)) != "" {
					tetherID := w.resolveTetherID()
					ids, err := w.store.CleaveAndWrite(string(raw), tetherID)
					if err != nil {
						w.statusMsg = fmt.Sprintf("Drop error: %v", err)
					} else if len(ids) > 0 {
						w.statusMsg = fmt.Sprintf("Dropped %d stone(s): %s", len(ids), strings.Join(ids, ", "))
					}
				}
			}
		}
		if _, err := w.store.SyncIndex(false); err != nil {
			w.statusMsg = fmt.Sprintf("Re-index error: %v", err)
		} else if !m.isDrop && m.carveSlug == "" {
			w.statusMsg = "Updated stone and re-indexed quarry and monoliths"
		}
		if sess, err := w.store.LoadSession(w.session.Name); err == nil {
			w.session = sess
		}
		w.debounceSeq++
		return w, w.queryHorizonCmd(w.debounceSeq)

	case tea.KeyMsg:
		switch w.mode {
		case modeChisel:
			return w.updateChiselMode(m)
		case modeSectionPrompt:
			return w.updateSectionPromptMode(m)
		case modeCarvePrompt:
			return w.updateCarvePromptMode(m)
		default:
			return w.updateNormalMode(m)
		}
	}

	return w, nil
}

func (w *Workbench) updateChiselMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		w.chiselInput.Blur()
		w.mode = modeNormal
		current := w.chiselInput.Value()
		if w.view == ViewCairn {
			w.session.ChiselText = strings.TrimSpace(current)
		} else {
			w.dropDraft = current
		}
		w.lastQueriedInput = current
		w.debounceSeq++
		if w.view == ViewCairn {
			w.statusMsg = "Saved Cairn Goal — slide down matches (j/k) and press Space to stack stones"
			return w, tea.Batch(w.persistSessionCmd(), w.queryHorizonCmd(w.debounceSeq))
		}
		w.statusMsg = "Browsing matching stones (j/k to select, e/Enter to edit in $EDITOR, i to resume typing)"
		return w, w.queryHorizonCmd(w.debounceSeq)

	case tea.KeyCtrlU:
		return w.handleClearAction()

	case tea.KeyCtrlS:
		if w.view == ViewDrop {
			return w.dropStoneFromInput()
		}
		w.chiselInput.Blur()
		w.mode = modeNormal
		w.session.ChiselText = strings.TrimSpace(w.chiselInput.Value())
		w.lastQueriedInput = w.chiselInput.Value()
		w.debounceSeq++
		w.statusMsg = "Saved Cairn Goal and updated matching stones"
		return w, tea.Batch(w.persistSessionCmd(), w.queryHorizonCmd(w.debounceSeq))
	}

	var cmd tea.Cmd
	w.chiselInput, cmd = w.chiselInput.Update(msg)
	current := w.chiselInput.Value()
	if w.view == ViewCairn {
		w.session.ChiselText = strings.TrimSpace(current)
	} else {
		w.dropDraft = current
	}

	// Trigger immediately on word boundary (Space / Enter), >= 4 character buffer change, or clearing to empty
	charDelta := absInt(len(current) - len(w.lastQueriedInput))
	isWordBoundary := msg.Type == tea.KeySpace || msg.Type == tea.KeyEnter || msg.String() == " "
	becameEmpty := strings.TrimSpace(current) == "" && strings.TrimSpace(w.lastQueriedInput) != ""

	w.debounceSeq++
	seq := w.debounceSeq
	if isWordBoundary || charDelta >= 4 || becameEmpty {
		w.lastQueriedInput = current
		w.refreshHorizonSync()
		return w, cmd
	}

	debounceCmd := tea.Tick(400*time.Millisecond, func(time.Time) tea.Msg {
		return debounceQueryMsg{seq: seq}
	})
	return w, tea.Batch(cmd, debounceCmd)
}

func (w *Workbench) refreshHorizonSync() {
	w.hits = w.computeHorizonHits()
	if w.mode == modeChisel {
		w.horizonCursor = 0
		w.activePane = paneMatches
	} else if w.horizonCursor >= len(w.hits) {
		w.horizonCursor = maxInt(0, len(w.hits)-1)
	}
}

func (w *Workbench) handleClearAction() (tea.Model, tea.Cmd) {
	w.chiselInput.SetValue("")
	w.lastQueriedInput = ""
	w.horizonCursor = 0
	w.debounceSeq++

	if w.view == ViewCairn {
		w.session.ChiselText = ""
		w.session.Items = nil
		w.breadcrumbs = nil
		w.cairnCursor = 0
		w.refreshHorizonSync()
		w.statusMsg = "Cleared Goal & Cairn stack — ready to start a new Cairn"
		return w, w.persistSessionCmd()
	}

	w.dropDraft = ""
	w.refreshHorizonSync()
	w.statusMsg = "Cleared stone draft"
	return w, nil
}

func (w *Workbench) dropStoneFromInput() (tea.Model, tea.Cmd) {
	raw := strings.TrimSpace(w.chiselInput.Value())
	if raw == "" {
		w.statusMsg = "Input is empty — write a stone before pressing Ctrl+S"
		return w, nil
	}
	tetherID := w.resolveTetherID()
	ids, err := w.store.CleaveAndWrite(raw, tetherID)
	if err != nil {
		w.statusMsg = fmt.Sprintf("Drop error: %v", err)
		return w, nil
	}
	if _, err := w.store.SyncIndex(false); err != nil {
		w.statusMsg = fmt.Sprintf("Re-index error: %v", err)
		return w, nil
	}
	w.chiselInput.SetValue("")
	w.dropDraft = ""
	w.lastQueriedInput = ""
	w.horizonCursor = 0
	w.debounceSeq++
	w.refreshHorizonSync()
	w.statusMsg = fmt.Sprintf("Dropped %d stone(s): %s", len(ids), strings.Join(ids, ", "))
	return w, nil
}

func (w *Workbench) resolveTetherID() string {
	if w.dropTetherID != "" {
		return w.dropTetherID
	}
	return w.lastStackedStoneID()
}

func (w *Workbench) updateSectionPromptMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		w.sectionInput.Blur()
		w.sectionInput.SetValue("")
		w.mode = modeNormal
		w.statusMsg = "Cancelled section header"
		return w, nil
	case tea.KeyEnter:
		title := strings.TrimSpace(w.sectionInput.Value())
		w.sectionInput.Blur()
		w.sectionInput.SetValue("")
		w.mode = modeNormal
		if title != "" {
			w.session.Items = append(w.session.Items, store.SessionItem{
				Position:   len(w.session.Items),
				ItemType:   "header",
				HeaderText: title,
			})
			w.cairnCursor = len(w.session.Items) - 1
			w.statusMsg = fmt.Sprintf("Added section header ## %s", title)
			return w, w.persistSessionCmd()
		}
		return w, nil
	}
	var cmd tea.Cmd
	w.sectionInput, cmd = w.sectionInput.Update(msg)
	return w, cmd
}

func (w *Workbench) updateCarvePromptMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.Type {
	case tea.KeyEsc:
		w.carveInput.Blur()
		w.carveInput.SetValue("")
		w.mode = modeNormal
		w.statusMsg = "Cancelled Monolith carve"
		return w, nil
	case tea.KeyEnter:
		slug := store.SanitizeSlug(w.carveInput.Value())
		w.carveInput.Blur()
		w.carveInput.SetValue("")
		w.mode = modeNormal
		if slug == "" {
			w.statusMsg = "Monolith slug cannot be empty"
			return w, nil
		}
		return w.launchCarveEditor(slug)
	}
	var cmd tea.Cmd
	w.carveInput, cmd = w.carveInput.Update(msg)
	return w, cmd
}

func (w *Workbench) launchCarveEditor(slug string) (tea.Model, tea.Cmd) {
	tmp, err := os.CreateTemp("", "cairn-carve-*.md")
	if err != nil {
		w.statusMsg = fmt.Sprintf("Temp file error: %v", err)
		return w, nil
	}
	tmpPath := tmp.Name()

	var draft strings.Builder
	titleWords := strings.Split(slug, "-")
	for i, tw := range titleWords {
		if len(tw) > 0 {
			titleWords[i] = strings.ToUpper(tw[:1]) + tw[1:]
		}
	}
	draft.WriteString("# ")
	draft.WriteString(strings.Join(titleWords, " "))
	draft.WriteString("\n\n")

	if goal := strings.TrimSpace(w.session.ChiselText); goal != "" {
		draft.WriteString("> **Goal:** ")
		draft.WriteString(goal)
		draft.WriteString("\n\n")
	}

	var consumed []string
	for _, it := range w.session.Items {
		if it.ItemType == "header" {
			draft.WriteString("## ")
			draft.WriteString(strings.TrimSpace(it.HeaderText))
			draft.WriteString("\n\n")
		} else if it.ItemType == "stone" {
			if it.NoteID != "" && !strings.HasPrefix(it.NoteID, "monolith:") {
				consumed = append(consumed, it.NoteID)
			}
			body := strings.TrimSpace(it.Body)
			if body == "" && it.NoteID != "" {
				if n, ok, err := w.store.GetNote(it.NoteID); err == nil && ok {
					body = strings.TrimSpace(n.Body)
				}
			}
			if body != "" {
				draft.WriteString(body)
				draft.WriteString("\n\n")
			}
		}
	}

	_, _ = tmp.WriteString(strings.TrimSpace(draft.String()) + "\n")
	_ = tmp.Close()

	editor := strings.TrimSpace(os.Getenv("EDITOR"))
	if editor == "" {
		editor = "vi"
	}
	cmd := exec.Command(editor, tmpPath)
	return w, tea.ExecProcess(cmd, func(err error) tea.Msg {
		return editorFinishedMsg{
			tempPath:    tmpPath,
			carveSlug:   slug,
			consumedIDs: consumed,
			err:         err,
		}
	})
}

func (w *Workbench) switchView(target ViewMode, focusInput bool) (tea.Model, tea.Cmd) {
	// Save current view's input text before switching
	if w.view == ViewDrop {
		w.dropDraft = w.chiselInput.Value()
	} else {
		w.session.ChiselText = strings.TrimSpace(w.chiselInput.Value())
	}

	w.view = target
	w.horizonCursor = 0
	if target == ViewDrop {
		w.chiselInput.Placeholder = "Write your potential stone (use --- on its own line to cleave multiple; Ctrl+S to drop, Ctrl+U to clear, Esc to select existing match)..."
		w.chiselInput.SetValue(w.dropDraft)
		w.lastQueriedInput = w.dropDraft
		w.activePane = paneMatches
		if focusInput {
			w.mode = modeChisel
			w.chiselInput.Focus()
			w.statusMsg = "Drop View: Draft a new stone or Esc to update an overlapping match"
			w.debounceSeq++
			return w, tea.Batch(textarea.Blink, w.queryHorizonCmd(w.debounceSeq))
		}
		w.statusMsg = "Switched to Drop View (i/c to write stone, j/k to browse matches, e/Enter to edit)"
	} else {
		w.chiselInput.Placeholder = "Write your Cairn Goal to filter supporting stones (Ctrl+U to clear Goal & Cairn stack, Esc to browse & stack)..."
		w.chiselInput.SetValue(w.session.ChiselText)
		w.lastQueriedInput = w.session.ChiselText
		w.statusMsg = "Switched to Cairn View (Space to stack stones, m to Carve Monolith, Ctrl+U to reset Cairn)"
	}
	w.debounceSeq++
	w.refreshHorizonSync()
	return w, nil
}

func (w *Workbench) updateNormalMode(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	switch msg.String() {
	case "q", "ctrl+c":
		_ = w.store.SaveSession(w.session)
		_, _ = w.store.WriteTrailFile(w.session)
		return w, tea.Quit

	case "tab":
		if w.view == ViewCairn {
			return w.switchView(ViewDrop, false)
		}
		return w.switchView(ViewCairn, false)

	case "ctrl+s":
		if w.view == ViewDrop {
			return w.dropStoneFromInput()
		}
		return w, nil

	case "ctrl+u":
		return w.handleClearAction()

	case "1":
		w.activePane = paneMatches
		w.statusMsg = "Focused 1. MATCHING STONES"
		return w, nil

	case "2":
		if w.view == ViewCairn {
			w.activePane = paneCairn
			w.statusMsg = "Focused 2. CAIRN STACK"
		}
		return w, nil

	case "j", "down":
		if w.view == ViewCairn && w.activePane == paneCairn {
			if w.cairnCursor < len(w.session.Items)-1 {
				w.cairnCursor++
			}
		} else {
			if w.horizonCursor < len(w.hits)-1 {
				w.horizonCursor++
			}
		}
		return w, nil

	case "k", "up":
		if w.view == ViewCairn && w.activePane == paneCairn {
			if w.cairnCursor > 0 {
				w.cairnCursor--
			}
		} else {
			if w.horizonCursor > 0 {
				w.horizonCursor--
			}
		}
		return w, nil

	case "l", "right":
		if note, ok := w.activeNote(); ok {
			w.breadcrumbs = append(w.breadcrumbs, note.ID)
			w.horizonCursor = 0
			w.debounceSeq++
			w.statusMsg = fmt.Sprintf("Walked trail into %s (%d breadcrumbs)", note.ID, len(w.breadcrumbs))
			return w, w.queryHorizonCmd(w.debounceSeq)
		}
		return w, nil

	case "h", "left":
		if len(w.breadcrumbs) > 0 {
			popped := w.breadcrumbs[len(w.breadcrumbs)-1]
			w.breadcrumbs = w.breadcrumbs[:len(w.breadcrumbs)-1]
			w.horizonCursor = 0
			w.debounceSeq++
			w.statusMsg = fmt.Sprintf("Stepped back from %s (%d breadcrumbs)", popped, len(w.breadcrumbs))
			return w, w.queryHorizonCmd(w.debounceSeq)
		}
		return w, nil

	case " ":
		if note, ok := w.activeNote(); ok {
			for _, it := range w.session.Items {
				if it.ItemType == "stone" && it.NoteID == note.ID {
					w.statusMsg = fmt.Sprintf("%s is already stacked on Cairn", note.ID)
					return w, nil
				}
			}
			w.session.Items = append(w.session.Items, store.SessionItem{
				Position:   len(w.session.Items),
				ItemType:   "stone",
				NoteID:     note.ID,
				Body:       note.Body,
				IsMonolith: note.IsMonolith,
			})
			w.cairnCursor = len(w.session.Items) - 1
			w.debounceSeq++
			w.statusMsg = fmt.Sprintf("Stacked %s onto Cairn (press m in Cairn View to Carve Monolith)", note.ID)
			return w, tea.Batch(w.persistSessionCmd(), w.queryHorizonCmd(w.debounceSeq))
		}
		return w, nil

	case "m":
		if w.view == ViewCairn {
			stacked := w.session.StackedIDs()
			if len(stacked) == 0 {
				w.statusMsg = "Stack at least one stone onto your Cairn (Space) before carving a Monolith"
				return w, nil
			}
			w.mode = modeCarvePrompt
			w.activePane = paneCairn
			defaultSlug := store.SanitizeSlug(w.session.ChiselText)
			w.carveInput.SetValue(defaultSlug)
			w.carveInput.Focus()
			w.statusMsg = "Enter Monolith slug (Enter to synthesize in $EDITOR, Esc to cancel)..."
			return w, textinput.Blink
		}
		return w, nil

	case "t":
		if note, ok := w.activeNote(); ok {
			lastID := w.lastStackedStoneID()
			if lastID == "" {
				w.statusMsg = "No stone on Cairn stack to tether to"
				return w, nil
			}
			if err := w.store.AddTrail(note.ID, lastID); err != nil {
				w.statusMsg = fmt.Sprintf("Tether error: %v", err)
				return w, nil
			}
			w.debounceSeq++
			w.statusMsg = fmt.Sprintf("Tethered %s <-> %s in trails.tsv", note.ID, lastID)
			return w, w.queryHorizonCmd(w.debounceSeq)
		}
		return w, nil

	case "J":
		if w.view == ViewCairn && len(w.session.Items) > 1 && w.cairnCursor >= 0 && w.cairnCursor < len(w.session.Items)-1 {
			idx := w.cairnCursor
			w.session.Items[idx], w.session.Items[idx+1] = w.session.Items[idx+1], w.session.Items[idx]
			w.cairnCursor++
			w.debounceSeq++
			w.statusMsg = "Moved item down in Cairn stack"
			return w, tea.Batch(w.persistSessionCmd(), w.queryHorizonCmd(w.debounceSeq))
		}
		return w, nil

	case "K":
		if w.view == ViewCairn && len(w.session.Items) > 1 && w.cairnCursor > 0 && w.cairnCursor < len(w.session.Items) {
			idx := w.cairnCursor
			w.session.Items[idx], w.session.Items[idx-1] = w.session.Items[idx-1], w.session.Items[idx]
			w.cairnCursor--
			w.debounceSeq++
			w.statusMsg = "Moved item up in Cairn stack"
			return w, tea.Batch(w.persistSessionCmd(), w.queryHorizonCmd(w.debounceSeq))
		}
		return w, nil

	case "s":
		if w.view == ViewCairn {
			w.mode = modeSectionPrompt
			w.activePane = paneCairn
			w.sectionInput.SetValue("")
			w.sectionInput.Focus()
			w.statusMsg = "Enter virtual section header title..."
			return w, textinput.Blink
		}
		return w, nil

	case "x":
		if w.view == ViewCairn && w.activePane == paneCairn {
			if len(w.session.Items) > 0 && w.cairnCursor >= 0 && w.cairnCursor < len(w.session.Items) {
				removed := w.session.Items[w.cairnCursor]
				w.session.Items = append(w.session.Items[:w.cairnCursor], w.session.Items[w.cairnCursor+1:]...)
				if w.cairnCursor >= len(w.session.Items) && w.cairnCursor > 0 {
					w.cairnCursor--
				}
				label := removed.NoteID
				if removed.ItemType == "header" {
					label = "## " + removed.HeaderText
				}
				w.debounceSeq++
				w.statusMsg = fmt.Sprintf("Removed %s from Cairn stack", label)
				return w, tea.Batch(w.persistSessionCmd(), w.queryHorizonCmd(w.debounceSeq))
			}
			return w, nil
		}
		if (w.view == ViewDrop || w.activePane == paneMatches) && len(w.hits) > 0 && w.horizonCursor < len(w.hits) {
			target := w.hits[w.horizonCursor].Note
			if err := w.store.Erode(target.ID); err != nil {
				w.statusMsg = fmt.Sprintf("Cannot erode: %v", err)
				return w, nil
			}
			w.debounceSeq++
			w.statusMsg = fmt.Sprintf("Eroded %s to quarry/.trash/", target.ID)
			return w, w.queryHorizonCmd(w.debounceSeq)
		}
		return w, nil

	case "i", "c":
		w.mode = modeChisel
		w.activePane = paneMatches
		w.chiselInput.Focus()
		if w.view == ViewDrop {
			w.statusMsg = "Editing Stone Draft (filters on Space / 4-char buffer; Ctrl+S to drop, Ctrl+U to clear, Esc to browse)"
		} else {
			w.statusMsg = "Editing Cairn Goal (filters on Space / 4-char buffer; Ctrl+U to clear Goal & Cairn, Esc to save)"
		}
		return w, textarea.Blink

	case "e":
		if note, ok := w.activeNote(); ok {
			path := w.store.NoteFilePath(note.ID)
			return w, w.openEditorCmd(path, false)
		}
		return w, nil

	case "n":
		w.dropDraft = ""
		return w.switchView(ViewDrop, true)

	case "enter":
		if w.view == ViewDrop {
			if note, ok := w.activeNote(); ok {
				path := w.store.NoteFilePath(note.ID)
				return w, w.openEditorCmd(path, false)
			}
			return w, nil
		}
		if w.activePane == paneCairn {
			if _, err := w.store.WriteTrailFile(w.session); err != nil {
				w.statusMsg = fmt.Sprintf("Write trail error: %v", err)
				return w, nil
			}
			trailPath := fmt.Sprintf("%s/.cairn/trail.md", w.store.RootDir)
			return w, w.openEditorCmd(trailPath, false)
		}
		return w, nil
	}

	return w, nil
}

func (w *Workbench) openEditorCmd(filePath string, isDrop bool) tea.Cmd {
	editor := strings.TrimSpace(os.Getenv("EDITOR"))
	if editor == "" {
		editor = "vi"
	}
	cmd := exec.Command(editor, filePath)
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		return editorFinishedMsg{
			tempPath: filePath,
			isDrop:   isDrop,
			err:      err,
		}
	})
}

func (w *Workbench) persistSessionCmd() tea.Cmd {
	sessCopy := *w.session
	itemsCopy := make([]store.SessionItem, len(w.session.Items))
	copy(itemsCopy, w.session.Items)
	sessCopy.Items = itemsCopy

	return func() tea.Msg {
		if err := w.store.SaveSession(&sessCopy); err != nil {
			return sessionSavedMsg{err: err}
		}
		_, err := w.store.WriteTrailFile(&sessCopy)
		return sessionSavedMsg{err: err}
	}
}

func (w *Workbench) queryHorizonCmd(seq int) tea.Cmd {
	hits := w.computeHorizonHits()
	return func() tea.Msg {
		return horizonResultMsg{
			seq:  seq,
			hits: hits,
		}
	}
}

func (w *Workbench) computeHorizonHits() []engine.ScoredHit {
	// In Drop View, filter strictly by the draft stone text across all notes (no stacked exclusions)
	if w.view == ViewDrop {
		return w.engine.QueryHorizon(w.chiselInput.Value(), nil, 16)
	}

	// In Cairn View, exclude already-stacked stones and combine Goal text + stacked stone connections
	var extraBodies []string
	stackedIDs := w.session.StackedIDs()

	if len(w.breadcrumbs) > 0 {
		lastBreadcrumb := w.breadcrumbs[len(w.breadcrumbs)-1]
		stackedIDs = append(stackedIDs, lastBreadcrumb)
		if n, ok, err := w.store.GetNote(lastBreadcrumb); err == nil && ok {
			extraBodies = append(extraBodies, n.Body)
		}
	}

	queryText := w.session.BuildQueryText(w.chiselInput.Value(), extraBodies...)
	return w.engine.QueryHorizon(queryText, stackedIDs, 16)
}

func (w *Workbench) activeNote() (store.Note, bool) {
	if w.mode == modeChisel {
		if len(w.hits) > 0 {
			return w.hits[0].Note, true
		}
		return store.Note{}, false
	}
	if w.view == ViewCairn && w.activePane == paneCairn {
		if w.cairnCursor >= 0 && w.cairnCursor < len(w.session.Items) {
			it := w.session.Items[w.cairnCursor]
			if it.ItemType == "stone" && it.NoteID != "" {
				if n, ok, err := w.store.GetNote(it.NoteID); err == nil && ok {
					return n, true
				}
			}
		}
	}
	if w.horizonCursor >= 0 && w.horizonCursor < len(w.hits) {
		return w.hits[w.horizonCursor].Note, true
	}
	return store.Note{}, false
}

func (w *Workbench) lastStackedStoneID() string {
	for i := len(w.session.Items) - 1; i >= 0; i-- {
		if w.session.Items[i].ItemType == "stone" && w.session.Items[i].NoteID != "" {
			return w.session.Items[i].NoteID
		}
	}
	return ""
}

// View implements tea.Model.
func (w *Workbench) View() string {
	if w.view == ViewDrop {
		return w.renderDropView()
	}
	return w.renderCairnView()
}

func (w *Workbench) renderCairnView() string {
	totalW := maxInt(90, w.width)
	totalH := maxInt(22, w.height)

	chiselBoxH := 5
	paneH := maxInt(12, totalH-chiselBoxH-4)

	matchesW := (totalW * 58) / 100
	cairnW := totalW - matchesW - 4

	focusedBorder := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("214")).
		Padding(0, 1)
	unfocusedBorder := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("240")).
		Padding(0, 1)

	chiselBorder := unfocusedBorder
	if w.mode == modeChisel {
		chiselBorder = focusedBorder
	}
	chiselBox := chiselBorder.Width(totalW - 2).Height(chiselBoxH).Render(w.renderTopChiselBar(totalW - 4))

	styleFor := func(p focusPane, wWidth int) lipgloss.Style {
		base := unfocusedBorder
		if w.mode != modeChisel && w.activePane == p {
			base = focusedBorder
		}
		return base.Width(wWidth).Height(paneH)
	}

	matchesTitle := fmt.Sprintf("1. MATCHING STONES (%d unstacked — j/k: slide down list | Space: move stone to Cairn)", len(w.hits))
	matchesBox := styleFor(paneMatches, matchesW).Render(w.renderStonePreviewList(matchesTitle, matchesW-2, paneH-2))
	cairnBox := styleFor(paneCairn, cairnW).Render(w.renderCairn(cairnW-2, paneH-2))

	row := lipgloss.JoinHorizontal(lipgloss.Top, matchesBox, cairnBox)

	helpBar := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252")).
		Background(lipgloss.Color("236")).
		Width(totalW).
		Padding(0, 1).
		Render(fmt.Sprintf("%s  |  Tab:DropView i/c:Goal Ctrl+U:ResetCairn 1/2:Pane j/k:Nav Space:Stack m:CarveMonolith s:Section x:Remove e:Edit q:Quit", w.statusMsg))

	return lipgloss.JoinVertical(lipgloss.Left, chiselBox, row, helpBar)
}

func (w *Workbench) renderDropView() string {
	totalW := maxInt(90, w.width)
	totalH := maxInt(22, w.height)

	chiselBoxH := 6
	matchesBoxH := maxInt(12, totalH-chiselBoxH-4)

	focusedBorder := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("214")).
		Padding(0, 1)
	unfocusedBorder := lipgloss.NewStyle().
		Border(lipgloss.RoundedBorder()).
		BorderForeground(lipgloss.Color("240")).
		Padding(0, 1)

	topStyle := unfocusedBorder
	bottomStyle := focusedBorder
	if w.mode == modeChisel {
		topStyle = focusedBorder
		bottomStyle = unfocusedBorder
	}

	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("214"))
	hintStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("245"))

	var topB strings.Builder
	topB.WriteString(titleStyle.Render("DROP VIEW — Write Potential Stone"))
	topB.WriteString("  ")
	topB.WriteString(hintStyle.Render("(Ctrl+S: drop new stone | Ctrl+U: clear | Esc: select existing stone below | Tab: Cairn View)"))
	topB.WriteString("\n")
	topB.WriteString(w.chiselInput.View())

	matchesTitle := fmt.Sprintf("MATCHING STONES (%d matches — verify your stone is new or press Esc then e/Enter to update an existing stone)", len(w.hits))
	topBox := topStyle.Width(totalW - 2).Height(chiselBoxH).Render(topB.String())
	bottomBox := bottomStyle.Width(totalW - 2).Height(matchesBoxH).Render(w.renderStonePreviewList(matchesTitle, totalW-4, matchesBoxH-2))

	helpBar := lipgloss.NewStyle().
		Foreground(lipgloss.Color("252")).
		Background(lipgloss.Color("236")).
		Width(totalW).
		Padding(0, 1).
		Render(fmt.Sprintf("%s  |  Tab:CairnView i/c:Write Ctrl+S:Drop Ctrl+U:Clear j/k:Nav e/Enter:Edit Stone Space:Stack q:Quit", w.statusMsg))

	return lipgloss.JoinVertical(lipgloss.Left, topBox, bottomBox, helpBar)
}

func (w *Workbench) renderTopChiselBar(width int) string {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("214"))
	hintStyle := lipgloss.NewStyle().Foreground(lipgloss.Color("245"))

	var b strings.Builder
	b.WriteString(titleStyle.Render(fmt.Sprintf("CAIRN GOAL (%s)", w.session.Name)))
	b.WriteString("  ")
	if w.mode == modeChisel {
		b.WriteString(hintStyle.Render("[Editing Goal — filters on Space / 4-char buffer | Ctrl+U: clear Goal & Cairn | Esc: browse & stack]"))
	} else {
		b.WriteString(hintStyle.Render("[i/c: edit Goal | Ctrl+U: clear Goal & Cairn stack | m: Carve Monolith | Tab: Drop View]"))
	}
	b.WriteString("\n")
	b.WriteString(w.chiselInput.View())
	return b.String()
}

func (w *Workbench) renderStonePreviewList(title string, width, height int) string {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("214"))
	var b strings.Builder
	b.WriteString(titleStyle.Render(title))
	if len(w.breadcrumbs) > 0 {
		b.WriteString(fmt.Sprintf(" [trail:%d]", len(w.breadcrumbs)))
	}
	b.WriteString("\n")
	b.WriteString(strings.Repeat("─", maxInt(10, width)))
	b.WriteString("\n")

	if len(w.hits) == 0 {
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("242")).Render("No matching stones found for the current filter."))
		return b.String()
	}

	// Keep the selected stone visible by computing a sliding window start index
	startIdx := 0
	if w.horizonCursor > 2 {
		startIdx = w.horizonCursor - 2
	}

	linesUsed := 2
	for idx := startIdx; idx < len(w.hits); idx++ {
		if linesUsed >= height-1 {
			break
		}
		hit := w.hits[idx]
		isSelected := idx == w.horizonCursor
		cursor := "  "
		if isSelected {
			cursor = "▸ "
		}
		badge := shortCategory(hit.Category)
		tier := stoneTierLabel(hit.Note)
		header := fmt.Sprintf("%s[%s %.2f] %s  [%s]", cursor, badge, hit.Score, hit.Note.ID, tier)
		if len(header) > width && width > 4 {
			header = header[:width-1] + "…"
		}
		if isSelected {
			header = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Render(header)
		} else {
			header = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("159")).Render(header)
		}
		b.WriteString(header)
		b.WriteString("\n")
		linesUsed++

		maxPreviewLines := 2
		if isSelected {
			maxPreviewLines = 4
		}
		wrapped := strings.Split(strings.TrimSpace(wrapText(hit.Note.Body, maxInt(24, width-6))), "\n")
		for lIdx, line := range wrapped {
			if lIdx >= maxPreviewLines || linesUsed >= height-1 {
				break
			}
			if lIdx == maxPreviewLines-1 && len(wrapped) > maxPreviewLines {
				line = truncateText(line, maxInt(16, width-8)) + " …"
			}
			b.WriteString("    ")
			b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Render(line))
			b.WriteString("\n")
			linesUsed++
		}

		if linesUsed < height-1 {
			b.WriteString("\n")
			linesUsed++
		}
	}

	return b.String()
}

func (w *Workbench) renderCairn(width, height int) string {
	titleStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("214"))
	ctaStyle := lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("120"))
	var b strings.Builder
	b.WriteString(titleStyle.Render(fmt.Sprintf("2. CAIRN STACK (%s)", w.session.Name)))
	b.WriteString("\n")

	if w.mode == modeSectionPrompt {
		b.WriteString(w.sectionInput.View())
		b.WriteString("\n")
	} else if w.mode == modeCarvePrompt {
		b.WriteString(ctaStyle.Render("Carve Monolith slug:"))
		b.WriteString("\n")
		b.WriteString(w.carveInput.View())
		b.WriteString("\n")
	} else if len(w.session.Items) > 0 {
		b.WriteString(ctaStyle.Render("★ [m] Carve Monolith from Cairn  |  [Ctrl+U] Clear Goal & Cairn"))
		b.WriteString("\n")
	}

	b.WriteString(strings.Repeat("─", maxInt(10, width)))
	b.WriteString("\n")

	if len(w.session.Items) == 0 {
		guide := "Cairn stack is blank.\n\n" +
			"1. Write your Cairn Goal above (i/c) to filter supporting stones.\n" +
			"2. Slide down the Matching Stones list on the left (j/k) and press Space to stack stones here.\n" +
			"3. Once stacked, press [m] to Carve a permanent Monolith from your Cairn."
		b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("244")).Render(wrapText(guide, maxInt(20, width-2))))
		return b.String()
	}

	linesUsed := 4
	for idx, item := range w.session.Items {
		if linesUsed >= height-1 {
			break
		}
		isSelected := idx == w.cairnCursor
		cursor := "  "
		if isSelected {
			cursor = "▸ "
		}
		if item.ItemType == "header" {
			line := fmt.Sprintf("%s## %s", cursor, item.HeaderText)
			if isSelected {
				line = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Render(line)
			} else {
				line = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("117")).Render(line)
			}
			b.WriteString(line)
			b.WriteString("\n")
			linesUsed++
			continue
		}

		header := fmt.Sprintf("%s[%s]", cursor, shortID(item.NoteID))
		if isSelected {
			header = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("229")).Render(header)
		} else {
			header = lipgloss.NewStyle().Bold(true).Foreground(lipgloss.Color("159")).Render(header)
		}
		b.WriteString(header)
		b.WriteString("\n")
		linesUsed++

		wrapped := strings.Split(strings.TrimSpace(wrapText(item.Body, maxInt(20, width-6))), "\n")
		for lIdx, line := range wrapped {
			if lIdx >= 2 || linesUsed >= height-1 {
				break
			}
			if lIdx == 1 && len(wrapped) > 2 {
				line = truncateText(line, maxInt(16, width-8)) + " …"
			}
			b.WriteString("    ")
			b.WriteString(lipgloss.NewStyle().Foreground(lipgloss.Color("250")).Render(line))
			b.WriteString("\n")
			linesUsed++
		}
	}

	return b.String()
}

func stoneTierLabel(note store.Note) string {
	if note.IsMonolith {
		return "Monolith"
	}
	if note.HasCitation || note.HasTrail {
		return "Anchored Stone"
	}
	return "Raw Stone"
}

func shortCategory(cat string) string {
	switch cat {
	case "Direct Match":
		return "Match"
	case "Monolith":
		return "Mono"
	default:
		return "Quarry"
	}
}

func shortID(id string) string {
	if strings.HasPrefix(id, "monolith:") {
		slug := strings.TrimPrefix(id, "monolith:")
		if len(slug) > 16 {
			return "m:" + slug[:16]
		}
		return "m:" + slug
	}
	if len(id) > 12 {
		return id[:12]
	}
	return id
}

func truncateText(s string, maxLen int) string {
	if len(s) <= maxLen || maxLen <= 3 {
		return s
	}
	return s[:maxLen-1] + "…"
}

func wrapText(s string, width int) string {
	if width <= 10 {
		return s
	}
	var out strings.Builder
	for _, para := range strings.Split(s, "\n") {
		words := strings.Fields(para)
		if len(words) == 0 {
			out.WriteByte('\n')
			continue
		}
		lineLen := 0
		for i, w := range words {
			if i > 0 && lineLen+1+len(w) > width {
				out.WriteByte('\n')
				lineLen = 0
			} else if i > 0 {
				out.WriteByte(' ')
				lineLen++
			}
			out.WriteString(w)
			lineLen += len(w)
		}
		out.WriteByte('\n')
	}
	return out.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func absInt(x int) int {
	if x < 0 {
		return -x
	}
	return x
}
