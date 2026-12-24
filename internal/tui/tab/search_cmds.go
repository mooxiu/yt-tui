package tab

import (
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"

	tuipkg "github.com/EugeneShtoka/yt-tui/internal/tui"
)

func (t Search) srchCmd(query string) tea.Cmd {
	query = strings.TrimSpace(query)
	// Capture the cache entry on the Update goroutine; commands run concurrently.
	cached, hit := t.cache[query]
	hit = hit && time.Now().Before(cached.expiresAt)
	return func() tea.Msg {
		ctx := t.ctx
		_ = t.backend.AddHistory(ctx, "", "search", query)
		if hit {
			result := cached.result
			result.cached = true
			return result
		}
		channels, videos, err := t.backend.Search(ctx, query)
		if err != nil {
			return srchResultMsg{TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabSearch}, query: query, err: err}
		}
		return srchResultMsg{TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabSearch}, query: query, channels: channels, videos: videos}
	}
}

func (t Search) srchLoadRecentCmd() tea.Cmd {
	return func() tea.Msg {
		queries, err := t.backend.SearchQueries(t.ctx)
		if err != nil {
			return nil
		}
		return srchRecentLoadedMsg{TabTarget: tuipkg.TabTarget{Tab: tuipkg.TabSearch}, queries: queries}
	}
}

func (t Search) srchDeleteRecentCmd(query string) tea.Cmd {
	return func() tea.Msg {
		_ = t.backend.DeleteSearchHistory(t.ctx, query)
		return nil
	}
}
