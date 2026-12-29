package engine

import "time"

// schedulerLate is how far behind the next run of every job may be before the
// scheduler counts as stopped.
const schedulerLate = 2 * time.Minute

// SchedulerAlive reports whether the app's scheduler is started: one that never
// was, or was shut down, has no run ahead of it. It does not say that each job
// gets through its work.
func SchedulerAlive() bool {
	return defaultScheduler != nil && defaultScheduler.alive(time.Now())
}

func (s *Scheduler) alive(now time.Time) bool {
	for _, job := range s.scheduler.Jobs() {
		if next, err := job.NextRun(); err == nil && next.After(now.Add(-schedulerLate)) {
			return true
		}
	}
	return false
}
