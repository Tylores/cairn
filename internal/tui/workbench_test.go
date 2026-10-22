package tui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"cairn/internal/engine"
	"cairn/internal/store"

	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
)

func newTestWorkbench(t *testing.T, initialView ViewMode) (*Workbench, []string) {
	t.Helper()
	tmpDir := t.TempDir()
	st, err := store.Open(tmpDir)
	if err != nil {
		t.Fatalf("store.Open: %v", err)
	}
	t.Cleanup(func() { _ = st.Close() })

	monoPath := filepath.Join(tmpDir, "monoliths", "consensus-architecture.md")
	if err := os.WriteFile(monoPath, []byte("# Consensus Architecture\n\nQuorum replication and leader election invariants."), 0o644); err != nil {
		t.Fatalf("write monolith: %v", err)
	}

	raw := "Alpha stone about raft leader lease and heartbeat intervals.\n---\n" +
		"Beta stone about sqlite wal fts5 lexical indexing.\n---\n" +
		"Gamma stone about bubbletea terminal user interface layout."
	ids, err := st.CleaveAndWrite(raw, "monolith:consensus-architecture")
	if err != nil {
		t.Fatalf("CleaveAndWrite: %v", err)
	}
	if _, err := st.SyncIndex(true); err != nil {
		t.Fatalf("SyncIndex: %v", err)
	}

	sess := &store.Session{
		Name:       "main",
		ChiselText: "raft leader lease",
		Items: []store.SessionItem{
			{
				Position: 0,
				ItemType: "stone",
				NoteID:   ids[0],
				Body:     "Alpha stone about raft leader lease and heartbeat intervals.",
			},
		},
	}
	if err := st.SaveSession(sess); err != nil {
		t.Fatalf("SaveSession: %v", err)
	}

	eng := engine.New(st)
	chisel := textarea.New()
	chisel.SetHeight(3)
	if initialView == ViewCairn {
		chisel.SetValue(sess.ChiselText)
	}

	wb := &Workbench{
		store:            st,
		engine:           eng,
		session:          sess,
		view:             initialView,
		activePane:       paneMatches,
		mode:             modeNormal,
		lastQueriedInput: chisel.Value(),
		chiselInput:      chisel,
		sectionInput:     textinput.New(),
		carveInput:       textinput.New(),
		width:            120,
		height:           34,
	}
	wb.hits = wb.computeHorizonHits()
	return wb, ids
}

func TestWorkbenchFilteringAndCtrlUReset(t *testing.T) {
	wb, ids := newTestWorkbench(t, ViewCairn)

	// Stacked stone ids[0] must be excluded from Cairn View matches
	for _, h := range wb.hits {
		if h.Note.ID == ids[0] {
			t.Fatalf("expected stacked stone %s to be excluded from Cairn View matches", ids[0])
		}
	}

	// Enter Chisel mode and type a live filter matching Beta stone ("sqlite wal")
	wb.mode = modeChisel
	wb.chiselInput.Focus()
	wb.chiselInput.SetValue("sqlite wal fts5")
	_, cmd := wb.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	if cmd != nil {
		_, _ = wb.Update(cmd())
	}

	if len(wb.hits) == 0 || wb.hits[0].Note.ID != ids[1] {
		t.Fatalf("expected top match to be Beta stone (%s), got %+v", ids[1], wb.hits)
	}

	// Verify Ctrl+U in Cairn View clears BOTH the Goal and the Cairn stack to start a blank Cairn
	_, clearCmd := wb.Update(tea.KeyMsg{Type: tea.KeyCtrlU})
	if strings.TrimSpace(wb.chiselInput.Value()) != "" || wb.session.ChiselText != "" {
		t.Fatalf("expected Ctrl+U to clear Goal text, got %q / %q", wb.chiselInput.Value(), wb.session.ChiselText)
	}
	if len(wb.session.Items) != 0 {
		t.Fatalf("expected Ctrl+U in Cairn View to clear Cairn stack, got %d items", len(wb.session.Items))
	}
	if clearCmd != nil {
		_ = clearCmd
	}

	// Verify blank Cairn renders empty stack prompt
	cairnOut := wb.View()
	if !strings.Contains(cairnOut, "Cairn stack is blank.") {
		t.Fatalf("expected blank Cairn View to display empty stack instructions")
	}
}

func TestWorkbenchTwoViewsAndMonolithBanner(t *testing.T) {
	wb, _ := newTestWorkbench(t, ViewCairn)

	// Cairn View with a stacked stone should show the unified Matching Stones list + Carve Monolith banner
	cairnOut := wb.View()
	if !strings.Contains(cairnOut, "1. MATCHING STONES") || !strings.Contains(cairnOut, "2. CAIRN STACK") {
		t.Fatalf("expected Cairn View to render Matching Stones and Cairn Stack panes")
	}
	if !strings.Contains(cairnOut, "Carve Monolith from Cairn") {
		t.Fatalf("expected Cairn View with stacked stones to display [m] Carve Monolith banner")
	}

	// Press Tab in normal mode to switch to Drop View (preserving Cairn stack)
	_, cmd := wb.Update(tea.KeyMsg{Type: tea.KeyTab})
	if wb.view != ViewDrop {
		t.Fatalf("expected Tab to switch to ViewDrop, got %v", wb.view)
	}
	if cmd != nil {
		_, _ = wb.Update(cmd())
	}
	if len(wb.session.Items) != 1 {
		t.Fatalf("expected Tab switch to preserve Cairn stack items, got %d", len(wb.session.Items))
	}

	// In Drop View, typing a filter should strictly filter out non-matching stones
	wb.mode = modeChisel
	wb.chiselInput.SetValue("bubbletea terminal")
	_, filterCmd := wb.Update(tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}})
	if filterCmd != nil {
		_, _ = wb.Update(filterCmd())
	}
	if len(wb.hits) != 1 {
		t.Fatalf("expected strictly 1 matching stone for 'bubbletea terminal' in Drop View, got %d", len(wb.hits))
	}

	// Press Ctrl+S in Drop View to drop the new stone
	wb.chiselInput.SetValue("Delta newly dropped stone about deterministic retrieval.")
	_, dropCmd := wb.Update(tea.KeyMsg{Type: tea.KeyCtrlS})
	if dropCmd != nil {
		_, _ = wb.Update(dropCmd())
	}
	if !strings.Contains(wb.statusMsg, "Dropped 1 stone(s):") {
		t.Fatalf("expected statusMsg to confirm dropped stone, got %q", wb.statusMsg)
	}
}
