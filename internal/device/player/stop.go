package player

import (
	"sync"
	"syscall"
	"time"
)

// stopGrace is how long Stop waits for a player to exit on SIGTERM before it is
// killed. It bounds how long a wedged player can delay quitting the TUI.
const stopGrace = 2 * time.Second

// processes tracks the running players a backend launched, so quitting can stop
// exactly those and never a player the user started themselves.
type processes struct {
	mu      sync.Mutex
	live    map[*Session]int // session → player pid, which is also its process group
	stopped bool
}

// add registers a just-started player. One that starts after Stop (a launch that
// was still in flight when the app quit) is terminated right away.
func (p *processes) add(sess *Session, pid int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.live == nil {
		p.live = make(map[*Session]int)
	}
	p.live[sess] = pid
	if p.stopped {
		sess.supersede()
		signalGroup(pid, syscall.SIGTERM)
	}
}

// remove forgets a player whose process has been reaped.
func (p *processes) remove(sess *Session) {
	p.mu.Lock()
	defer p.mu.Unlock()
	delete(p.live, sess)
}

// Stop terminates every player this backend launched and waits for them to exit.
func (p *processes) Stop() {
	p.mu.Lock()
	p.stopped = true
	sessions := make([]*Session, 0, len(p.live))
	for sess, pid := range p.live {
		sess.supersede() // a deliberate stop is not a failed playback
		signalGroup(pid, syscall.SIGTERM)
		sessions = append(sessions, sess)
	}
	p.mu.Unlock()

	grace := time.NewTimer(stopGrace)
	defer grace.Stop()
	for _, sess := range sessions {
		select {
		case <-sess.Done():
			continue
		case <-grace.C:
		}
		p.killRemaining()
		break
	}
}

func (p *processes) killRemaining() {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, pid := range p.live {
		signalGroup(pid, syscall.SIGKILL)
	}
}

// signalGroup signals the player's whole process group. Players are started with
// Setsid, so the group is theirs alone; it includes the yt-dlp that mpv runs
// while a stream is still loading.
func signalGroup(pid int, sig syscall.Signal) { _ = syscall.Kill(-pid, sig) }
