package tab

import (
	"slices"

	"github.com/EugeneShtoka/yt-tui/internal/tui/videotable"
)

// PanelColumnKeys returns the column keys a panel type offers for its primary,
// configurable list, in natural (default) order — the list its sort chord acts
// on where it has one. It is the single source of truth for column-selection
// validation (see app.ValidateColumns) and is derived from the very builders the
// tab constructors use, so the offered set and the rendered set can never drift.
// An unknown type returns nil (no columns offered).
func PanelColumnKeys(panelType string) []string {
	switch panelType {
	case "feed":
		return videotable.ColumnKeys(feedColumns())
	case "local":
		return videotable.ColumnKeys(localColumns())
	case "channels":
		return videotable.ColumnKeys(channelColumns())
	case "tags":
		return videotable.ColumnKeys(tagColumns())
	case "playlists":
		return videotable.ColumnKeys(playlistColumns())
	case "history":
		return videotable.ColumnKeys(historyColumns())
	case "activity":
		return videotable.ColumnKeys(activityColumns())
	case "downloading":
		return videotable.ColumnKeys(downloadingColumns())
	case "search":
		return videotable.ColumnKeys(searchVideoColumns())
	}
	return nil
}

// panelColumns picks the columns a panel shows: the ones its config lists or, when
// it lists none, all but hidden, the ones a panel of its type offers without showing
// them by default. sortKeys are the columns its sort chord may order by. Only a
// column the user left out takes its sort with it; one hidden by default does not.
func panelColumns[T any](all []videotable.ColumnDef[T], wantCols []string, hidden ...string) (cols []videotable.ColumnDef[T], sortKeys []string) {
	if len(wantCols) > 0 {
		cols = videotable.SelectColumns(all, wantCols)
		return cols, videotable.ColumnKeys(cols)
	}
	for _, c := range all {
		if !slices.Contains(hidden, c.Col.Key()) {
			cols = append(cols, c)
		}
	}
	return cols, videotable.ColumnKeys(all)
}
