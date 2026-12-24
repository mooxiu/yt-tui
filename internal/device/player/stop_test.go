package player

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// launchShell starts a stand-in player running script, which must create the file
// named by $0 once it is ready to be signaled.
func launchShell(t *testing.T, b *simpleBackend, script string) *Session {
	t.Helper()
	sh, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("no 'sh' binary available")
	}
	ready := filepath.Join(t.TempDir(), "ready")
	b.driver = fakeDriver{path: sh, args: []string{"-c", script, ready}}
	sess, err := b.Launch("vid1", "src", "title", 0)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	for deadline := time.Now().Add(5 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(ready); err == nil {
			return sess
		}
		if time.Now().After(deadline) {
			t.Fatal("stand-in player never became ready")
		}
	}
}

func waitDone(t *testing.T, sess *Session) {
	t.Helper()
	select {
	case <-sess.Done():
	case <-time.After(3 * time.Second):
		t.Fatal("player still running after Stop")
	}
}

func TestStopIdle(t *testing.T) {
	newSimpleBackend(fakeDriver{}).Stop() // must neither panic nor block
}

// TestStopEndsEveryPlayer: the simple backend allows overlapping playbacks, and
// none of them may outlive the app. A deliberate stop is not a failed playback.
func TestStopEndsEveryPlayer(t *testing.T) {
	b := newSimpleBackend(nil)
	const script = `: > "$0"; while :; do sleep 0.05; done`
	first, second := launchShell(t, b, script), launchShell(t, b, script)

	b.Stop()

	for _, sess := range []*Session{first, second} {
		waitDone(t, sess)
		if _, ok := sess.Result(); ok {
			t.Error("a deliberately stopped player must not report a result")
		}
	}
}

// TestStopKillsUnresponsivePlayer: a player that ignores SIGTERM is killed once
// the grace period is over.
func TestStopKillsUnresponsivePlayer(t *testing.T) {
	b := newSimpleBackend(nil)
	sess := launchShell(t, b, `trap '' TERM; : > "$0"; while :; do sleep 0.05; done`)
	b.Stop()
	waitDone(t, sess)
}

// TestLaunchAfterStopIsTerminated: a launch still in flight when the app quits
// must not leave a player behind.
func TestLaunchAfterStopIsTerminated(t *testing.T) {
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("no 'sleep' binary available")
	}
	b := newSimpleBackend(fakeDriver{path: sleep, args: []string{"30"}})
	b.Stop()
	sess, err := b.Launch("vid1", "src", "title", 0)
	if err != nil {
		t.Fatalf("Launch: %v", err)
	}
	waitDone(t, sess)
}
