package main

import (
	"context"
	"testing"
	"time"

	"github.com/EugeneShtoka/yt-tui/internal/api/apitest"
	"github.com/EugeneShtoka/yt-tui/internal/config"
	"github.com/EugeneShtoka/yt-tui/internal/device/player"
	"github.com/EugeneShtoka/yt-tui/internal/tui/app"
)

type diagnosticBackend struct {
	apitest.NopBackend
	called bool
}

func (b *diagnosticBackend) CheckAvailability(ctx context.Context) ([]config.ConfigIssue, error) {
	b.called = true
	return []config.ConfigIssue{{Severity: config.SeverityWarning, Message: "test issue"}}, ctx.Err()
}

func TestStartupDiagnosticsAreDeferred(t *testing.T) {
	// No local yt-dlp is needed for this test.
	t.Setenv("PATH", t.TempDir())
	backend := &diagnosticBackend{}
	cmd := startupDiagnosticsCmd(t.Context(), backend)
	if backend.called {
		t.Fatal("creating startup diagnostics must not run checks")
	}
	msg, ok := cmd().(app.StartupDiagnosticsMsg)
	if !ok || !backend.called || len(msg.Issues) != 1 {
		t.Fatalf("command did not deliver background checks: %#v", msg)
	}
}

// TestRunPositionTrackerArgValidation covers the tracker subcommand's argument
// handling — the paths that reject bad input before touching the config or DB.
func TestRunPositionTrackerArgValidation(t *testing.T) {
	tests := []struct {
		name string
		args []string
	}{
		{"no args", nil},
		{"missing pid", []string{"vid1"}},
		{"too many args", []string{"vid1", "123", "extra"}},
		{"non-numeric pid", []string{"vid1", "notapid"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := runPositionTracker(tt.args); err == nil {
				t.Errorf("runPositionTracker(%q): got nil error, want a validation error", tt.args)
			}
		})
	}
}

type stopPlayer struct {
	player.Backend
	info    player.ActivePlayback
	active  bool
	stopped bool
}

func (p *stopPlayer) Active() (player.ActivePlayback, bool) { return p.info, p.active && !p.stopped }
func (p *stopPlayer) Stop()                                 { p.stopped = true }

type savedPosition struct {
	id string
	ms int64
}

func (s *savedPosition) SaveVideoPosition(_ context.Context, id string, ms int64) error {
	s.id, s.ms = id, ms
	return nil
}

// TestStopPlayback: quitting always stops the player, and saves the position only
// when there is one to save.
func TestStopPlayback(t *testing.T) {
	playing := player.ActivePlayback{VideoID: "v1", Position: 90 * time.Second}
	tests := []struct {
		name   string
		info   player.ActivePlayback
		active bool
		want   savedPosition
	}{
		{"playing", playing, true, savedPosition{"v1", 90_000}},
		{"position unknown", player.ActivePlayback{VideoID: "v1"}, true, savedPosition{}},
		{"idle", playing, false, savedPosition{}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pl, saved := &stopPlayer{info: tt.info, active: tt.active}, savedPosition{}
			stopPlayback(pl, &saved)
			if !pl.stopped {
				t.Error("player was not stopped")
			}
			if saved != tt.want {
				t.Errorf("saved %+v, want %+v", saved, tt.want)
			}
		})
	}
	stopPlayback(nil, &savedPosition{}) // no player installed: must not panic
}
