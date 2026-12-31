package main

import (
	"context"
	"time"
)

func (a *client) currentTime() time.Time {
	if a.now != nil {
		return a.now()
	}
	return time.Now()
}

func (a *client) pauseForSchedule() {
	a.stopWork()
	a.paused.Set(true)
	a.scheduleWaiting.Set(true)
	a.userPaused = false
	a.manualOverride = false
}

func (a *client) stopSchedulerLoop() {
	if a.stopScheduler != nil {
		a.stopScheduler()
		a.stopScheduler = nil
	}
	a.schedulerWG.Wait()
}

func (a *client) restartScheduler() {
	a.stopSchedulerLoop()
	if a.index == nil || a.needsScope() || !a.schedule.Peek().Enabled {
		return
	}
	ctx, cancel := context.WithCancel(a.ctx)
	a.stopScheduler = cancel
	a.schedulerWG.Go(func() {
		for {
			sched := a.index.UpdateSchedule()
			if !sched.Enabled {
				return
			}
			now := a.currentTime()
			wait := sched.NextTransition(now).Sub(now)
			if wait < time.Second {
				wait = time.Second
			}
			if wait > 30*time.Second {
				wait = 30 * time.Second
			}
			timer := time.NewTimer(wait)
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case <-timer.C:
				a.post(ctx, a.evaluateSchedule)
			}
		}
	})
}

func (a *client) evaluateSchedule() {
	if a.index == nil || a.needsScope() || a.savingScope {
		return
	}
	sched := a.schedule.Peek()
	if !sched.Enabled {
		a.scheduleWaiting.Set(false)
		return
	}
	if sched.Contains(a.currentTime()) {
		a.scheduleWaiting.Set(false)
		a.manualOverride = false
		if !a.userPaused && a.paused.Peek() {
			a.startScan(false)
		}
		return
	}
	if a.manualOverride {
		if !a.workingPeek() {
			a.pauseForSchedule()
		}
		return
	}
	if a.userPaused {
		return
	}
	if !a.paused.Peek() || !a.scheduleWaiting.Peek() {
		a.pauseForSchedule()
	}
}

func (a *client) maybeFinishManualOverride() {
	if !a.manualOverride || a.workingPeek() {
		return
	}
	if sched := a.schedule.Peek(); sched.Enabled && !sched.Contains(a.currentTime()) {
		a.pauseForSchedule()
	} else {
		a.manualOverride = false
	}
}
