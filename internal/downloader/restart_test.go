package downloader

import (
	"errors"
	"slices"
	"testing"

	"github.com/EugeneShtoka/yt-tui/internal/config"
	"github.com/EugeneShtoka/yt-tui/internal/domain"
	"github.com/EugeneShtoka/yt-tui/internal/procexec"
	"github.com/EugeneShtoka/yt-tui/internal/procexec/procexectest"
)

func TestParseLineFinalPath(t *testing.T) {
	for _, tc := range []struct {
		name, want string
		lines      []string
	}{
		{"audio extracted", "/d/C - T.mp3", []string{
			"[download] Destination: /d/C - T.webm",
			"[ExtractAudio] Destination: /d/C - T.mp3",
			"Deleting original file /d/C - T.webm (pass -k to keep)",
		}},
		{"audio already in the format", "/d/C - T.m4a", []string{
			"[download] Destination: /d/C - T.m4a",
			"[ExtractAudio] Not converting audio /d/C - T.m4a; file is already in target format m4a",
		}},
		{"merged", "/d/C - T.mkv", []string{
			"[download] Destination: /d/C - T.f137.mp4",
			"[download] Destination: /d/C - T.f251.webm",
			`[Merger] Merging formats into "/d/C - T.mkv"`,
		}},
		{"already there", "/d/C - T.mkv", []string{"[download] /d/C - T.mkv has already been downloaded"}},
	} {
		got := ""
		for _, l := range tc.lines {
			if _, path := newProgressParser().parseLine(l); path != "" {
				got = path
			}
		}
		if got != tc.want {
			t.Errorf("%s: path = %q, want %q", tc.name, got, tc.want)
		}
	}
}

// Asking again for a download that failed has to start it, not leave the failed one
// in the queue while reporting success.
func TestStartReplacesFinishedItems(t *testing.T) {
	release := make(chan error)
	runner := procexectest.FakeRunner{New: func([]string) procexec.Cmd {
		return &procexectest.FakeCmd{WaitFn: func() error { return <-release }}
	}}
	d := NewWithRunner(&config.Config{}, newTestDB(t), runner)
	v := domain.Video{ID: "v", URL: "u"}
	events := d.Subscribe(t.Context())
	start := func(typ DownloadType, wantErr bool) {
		t.Helper()
		if err := d.Start(v, typ); (err != nil) != wantErr {
			t.Fatalf("Start(%s) = %v, want error: %v", typ, err, wantErr)
		}
	}
	finish := func(exit error, want Status) {
		t.Helper()
		release <- exit
		<-events
		if items := d.Items(); len(items) != 1 || items[0].Status != want {
			t.Fatalf("queue = %+v, want one %s item", items, want)
		}
	}

	start(TypeVideo, false)
	start(TypeVideo, false) // under way: nothing to do
	start(TypeAudio, true)  // under way as something else
	finish(errors.New("exit status 1"), StatusFailed)
	start(TypeVideo, false)
	finish(nil, StatusComplete)
	start(TypeAudio, false)
	finish(nil, StatusComplete)
	if got := d.Items()[0].Type; got != TypeAudio {
		t.Errorf("last download = %s, want audio", got)
	}
}

func TestDownloadArgsUseCookiesFile(t *testing.T) {
	cfg := &config.Config{DaemonConfig: config.DaemonConfig{CookiesFile: "/c.txt", Browser: "firefox"}}
	args := NewWithRunner(cfg, newTestDB(t), procexec.OS{}).buildArgs(&Item{Type: TypeVideo})
	i := slices.Index(args, "--cookies")
	if i < 0 || args[i+1] != "/c.txt" || slices.Contains(args, "--cookies-from-browser") {
		t.Errorf("args = %v, want the cookies file to take precedence over the browser", args)
	}
}
