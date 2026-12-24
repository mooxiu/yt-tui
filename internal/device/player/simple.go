package player

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"syscall"
	"time"
)

type simpleBackend struct {
	pauseControl
	processes
	driver Driver
}

func newSimpleBackend(driver Driver) *simpleBackend {
	return &simpleBackend{driver: driver}
}

func (s *simpleBackend) exec(args []string) (*Session, error) {
	null, err := os.Open(os.DevNull)
	if err != nil {
		return nil, fmt.Errorf("exec: open devnull: %w", err)
	}
	defer null.Close()
	args, socketDir, err := preparePauseControl(s.driver, args)
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(context.Background(), s.driver.Path(), args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	cmd.Stdout = null
	cmd.Stderr = null
	// Capture the player's console output when we can, so a launch that never
	// plays can be explained (see consoleLog). mpv reports yt-dlp's errors on
	// stdout and other players on stderr, so both go to the same log; /dev/null
	// stays the fallback.
	console := newConsoleLog()
	if f := console.file(); f != nil {
		cmd.Stdout = f
		cmd.Stderr = f
	}
	if err := cmd.Start(); err != nil {
		console.close()
		cleanupPauseControl(socketDir)
		return nil, fmt.Errorf("exec: %w", err)
	}
	sess := newSession(0)
	sess.setPosition(0, false) // simple backend has no position tracking
	s.pauseControl.set(socketDir, sess)
	s.processes.add(sess, cmd.Process.Pid)
	go func() {
		waitErr := cmd.Wait()
		s.processes.remove(sess)
		cleanupPauseControl(socketDir)
		sess.finishWith(waitErr, console.tail())
		console.close()
	}()
	return sess, nil
}

func (s *simpleBackend) Launch(_, source, title string, startAt time.Duration) (*Session, error) {
	return s.exec(s.driver.Args(source, title, startAt))
}

func (s *simpleBackend) LaunchAudio(_, source, title string, startAt time.Duration) (*Session, error) {
	return s.exec(s.driver.AudioArgs(source, title, startAt))
}

// Active always reports no trackable playback: the simple backend has no
// position tracking (no MPRIS), so there is nothing for a background tracker
// to hand off to.
func (s *simpleBackend) Active() (ActivePlayback, bool) { return ActivePlayback{}, false }

// Close is a no-op: there is nothing to release. Ending playback is Stop's job;
// with close_player_on_quit off the player is meant to survive the TUI quitting.
// The per-launch cmd.Wait() reaper goroutine in exec dies with the process.
func (s *simpleBackend) Close() {}
