package runner

import (
	"errors"
	"sync"
	"time"
)

// keyRefusedEvery is how often at most Local logs that the engine refuses its key while the refusal lasts.
const keyRefusedEvery = time.Minute

// keyRefusedLog is when Local last logged that the engine refused its key.
type keyRefusedLog struct {
	mu   sync.Mutex
	last time.Time
}

// keyRefused logs at Error that the engine refused Local's key, naming KeyEnv, once and then at most once every
// keyRefusedEvery on Work.Now's clock, since every loop meets the refusal on every try.
func (l *Local) keyRefused(err error) {
	now := l.now()
	l.keyRefusedLog.mu.Lock()
	due := l.keyRefusedLog.last.IsZero() || now.Sub(l.keyRefusedLog.last) >= keyRefusedEvery
	if due {
		l.keyRefusedLog.last = now
	}
	l.keyRefusedLog.mu.Unlock()
	if !due {
		return
	}
	l.logger().Error("the engine refused "+l.keyName()+"; trying again", "err", err)
}

// keyName is what the log calls Local's key, with KeyEnv when it is set.
func (l *Local) keyName() string {
	if l.KeyEnv == "" {
		return "the runner's key"
	}
	return "the runner's key in " + l.KeyEnv
}

func (l *Local) now() time.Time {
	if l.Work == nil || l.Work.Now == nil {
		return time.Now()
	}
	return l.Work.Now()
}

// logFailure logs err at Error with msg, or as keyRefused does when the engine refused Local's key.
func (l *Local) logFailure(err error, msg string) {
	if errors.Is(err, ErrWrongKey) {
		l.keyRefused(err)
		return
	}
	l.logger().Error(msg, "err", err)
}
