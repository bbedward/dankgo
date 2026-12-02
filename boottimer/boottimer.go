// Package boottimer provides a one-shot timer whose deadline keeps counting across system suspend.
// Linux uses a CLOCK_BOOTTIME timerfd since Go timers pause during sleep (golang/go#24595); other platforms use a standard timer.
package boottimer

import "time"

// Timer fires on C once per arming; a fire can race Reset, so treat C as a hint and re-check the deadline.
type Timer struct {
	C <-chan time.Time

	reset func(time.Duration)
	stop  func()
}

func (t *Timer) Reset(d time.Duration) { t.reset(d) }

// Stop releases the timer's resources; the timer is unusable afterwards.
func (t *Timer) Stop() { t.stop() }

func newStd(d time.Duration) *Timer {
	inner := time.NewTimer(d)
	return &Timer{
		C:     inner.C,
		reset: func(d time.Duration) { inner.Reset(d) },
		stop:  func() { inner.Stop() },
	}
}
