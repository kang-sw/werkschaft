package main

import (
	"context"

	"github.com/kang-sw/devenv/internal/wsagent"
	"github.com/kang-sw/devenv/internal/wsdashboard"
)

// dashboardArchiveRuntime joins runner facts with the scheduler's RAM inventory.
type dashboardArchiveRuntime struct {
	*wsagent.Runner
	cron *cronHost
}

func (r dashboardArchiveRuntime) ArchiveFacts(ids []string) map[string]wsdashboard.ArchiveRuntimeFacts {
	facts := r.Runner.ArchiveFacts(ids)
	if sched := r.cron.sched.Load(); sched != nil {
		for _, id := range ids {
			f := facts[id]
			f.CronScheduled = len(sched.List(id)) != 0
			if f.Known || f.CronScheduled {
				facts[id] = f
			}
		}
	} else {
		// The scheduler binds after StartDaemon returns; absence is not proof
		// that runner-owned sessions have no schedules during migration.
		for id, f := range facts {
			f.Busy = true
			facts[id] = f
		}
	}
	return facts
}

func (r dashboardArchiveRuntime) WaitArchiveReady(ctx context.Context) error {
	if r.Runner != nil {
		if err := r.Runner.WaitStartupLoaded(ctx); err != nil {
			return err
		}
	}
	if r.cron != nil {
		if err := r.cron.waitReady(ctx); err != nil {
			return err
		}
	}
	return nil
}

func bindArchiveRunner(r *wsagent.Runner, d *wsdashboard.Daemon, dir string) {
	r.SetArchivePromoter(d.PromoteSession)
	r.SetArchiveLocator(func(id string) []string {
		dirs := []string{wsdashboard.SessionDir(dir, id)}
		add := func(path string, ok bool) {
			if !ok || path == "" {
				return
			}
			for _, existing := range dirs {
				if path == existing {
					return
				}
			}
			dirs = append(dirs, path)
		}
		path, _, ok := d.ResolveSessionDir(id)
		add(path, ok)
		path, ok = d.ResolveArchiveCopy(id)
		add(path, ok)
		return dirs
	})
}

var _ wsdashboard.SessionArchiveRelations = dashboardArchiveRuntime{}
var _ wsdashboard.SessionArchiveReady = dashboardArchiveRuntime{}
var _ wsdashboard.SessionArchiveExpirer = dashboardArchiveRuntime{}
