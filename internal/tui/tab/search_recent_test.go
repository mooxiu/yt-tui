package tab

import (
	"context"
	"testing"

	tea "charm.land/bubbletea/v2"
)

// These tests characterize the Search tab's three-mode input/recent state
// machine (M-10): entering recent mode, walking input history, navigating the
// recent list, and the histIdx↔recent.cursor clamping on reload.

func newSearchTab() Search {
	return NewSearch(context.Background(), &fakeBackend{}, testKeys(), false)
}

func asSearch(t *testing.T, m tea.Model) Search {
	t.Helper()
	s, ok := m.(Search)
	if !ok {
		t.Fatalf("routeKey returned %T, want Search", m)
	}
	return s
}

func TestSearchEscLeavesInputForRecentMode(t *testing.T) {
	s := newSearchTab()
	s.input.Focus()
	s.recent.queries = []string{"a", "b"}
	s.height = 20

	m, _ := s.routeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	got := asSearch(t, m)
	if !got.recentMode {
		t.Fatal("Esc with history should enter recent mode")
	}
	if got.recent.cursor != 0 {
		t.Errorf("recent cursor = %d, want 0", got.recent.cursor)
	}

	// No history → nothing to select, but the input lets go of the keys all the same.
	empty := newSearchTab()
	empty.input.Focus()
	m2, _ := empty.routeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
	if e := asSearch(t, m2); e.InterceptsInput() || e.recent.cursor != -1 {
		t.Errorf("Esc with no history: focused %v, cursor %d; want neither", e.InterceptsInput(), e.recent.cursor)
	}
}

func TestSearchInputHistoryWalk(t *testing.T) {
	s := newSearchTab()
	s.input.Focus()
	s.recent.queries = []string{"newest", "mid", "oldest"}
	s.height = 20
	s.histIdx = -1

	// Up walks toward older entries, mirroring the query into the input.
	m, _ := s.routeKey(tea.KeyPressMsg{Code: tea.KeyUp})
	g := asSearch(t, m)
	if g.histIdx != 0 || g.input.Value() != "newest" {
		t.Fatalf("after 1st Up: histIdx=%d value=%q, want 0/\"newest\"", g.histIdx, g.input.Value())
	}
	m, _ = g.routeKey(tea.KeyPressMsg{Code: tea.KeyUp})
	g = asSearch(t, m)
	if g.histIdx != 1 || g.input.Value() != "mid" {
		t.Fatalf("after 2nd Up: histIdx=%d value=%q, want 1/\"mid\"", g.histIdx, g.input.Value())
	}
	// Down walks back; stepping past the newest clears the input and resets.
	m, _ = g.routeKey(tea.KeyPressMsg{Code: tea.KeyDown})
	g = asSearch(t, m)
	if g.histIdx != 0 {
		t.Fatalf("after Down: histIdx=%d, want 0", g.histIdx)
	}
	m, _ = g.routeKey(tea.KeyPressMsg{Code: tea.KeyDown})
	g = asSearch(t, m)
	if g.histIdx != -1 || g.input.Value() != "" {
		t.Errorf("after Down past newest: histIdx=%d value=%q, want -1/\"\"", g.histIdx, g.input.Value())
	}
}

func TestSearchRecentModeNavigateAndExit(t *testing.T) {
	s := newSearchTab()
	s.recentMode = true
	s.recent.queries = []string{"a", "b", "c"}
	s.recent.cursor = 0
	s.height = 20

	m, _ := s.routeKey(tea.KeyPressMsg{Code: 'j', Text: "j"}) // Down
	g := asSearch(t, m)
	if g.recent.cursor != 1 {
		t.Fatalf("after Down: recent cursor = %d, want 1", g.recent.cursor)
	}
	m, _ = g.routeKey(tea.KeyPressMsg{Code: tea.KeyEscape}) // exit recent mode
	if asSearch(t, m).recentMode {
		t.Error("Esc in recent mode should exit back to input")
	}
}

func TestSearchOnRecentLoadedClampsCursors(t *testing.T) {
	s := newSearchTab()
	s.recent.cursor = 5
	s.histIdx = 4

	m, _ := s.onRecentLoaded(srchRecentLoadedMsg{queries: []string{"x", "y"}})
	g := asSearch(t, m)
	if g.recent.cursor != 1 {
		t.Errorf("cursor not clamped to last index: got %d, want 1", g.recent.cursor)
	}
	if g.histIdx != -1 {
		t.Errorf("histIdx past end not reset: got %d, want -1", g.histIdx)
	}
}

// Opening the tab must leave the keys to the app, or tabbing through gets stuck; the
// input takes them once asked for, empty.
func TestSearchOpensWithoutFocus(t *testing.T) {
	for _, tc := range []struct {
		name string
		key  tea.KeyPressMsg
	}{
		{"filter key", tea.KeyPressMsg{Code: '/', Text: "/"}},
		{"enter", tea.KeyPressMsg{Code: tea.KeyEnter}},
	} {
		for _, queries := range [][]string{nil, {"a", "b"}} {
			s := newSearchTab()
			s.height = 20
			m, _ := s.onRecentLoaded(srchRecentLoadedMsg{queries: queries})
			s = asSearch(t, m)
			if s.InterceptsInput() {
				t.Fatal("a fresh Search tab takes every key")
			}
			m, _ = s.routeKey(tea.KeyPressMsg{Code: tea.KeyEscape})
			if s = asSearch(t, m); s.InterceptsInput() {
				t.Error("Esc focused the input with nothing selected")
			}
			m, _ = s.routeKey(tc.key)
			if s = asSearch(t, m); !s.InterceptsInput() || s.input.Value() != "" {
				t.Errorf("%s with %d recent: focused %v, value %q; want an empty focused input",
					tc.name, len(queries), s.InterceptsInput(), s.input.Value())
			}
		}
	}

	// The recent searches can be picked right away.
	s := newSearchTab()
	s.height = 20
	s.recent.queries = []string{"a", "b"}
	m, _ := s.routeKey(tea.KeyPressMsg{Code: 'j', Text: "j"})
	m, cmd := asSearch(t, m).routeKey(tea.KeyPressMsg{Code: tea.KeyEnter})
	if s = asSearch(t, m); cmd == nil || !s.loading || s.input.Value() != "a" {
		t.Errorf("down, enter: loading %v, query %q; want the first recent search to run", s.loading, s.input.Value())
	}
}
