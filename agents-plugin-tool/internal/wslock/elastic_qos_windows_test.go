//go:build windows

package wslock

import (
	"errors"
	"testing"

	"golang.org/x/sys/windows"
)

func TestElasticJobQoSPreservesLimitsAndDegradesIndependently(t *testing.T) {
	denied := errors.New("denied")
	for _, failure := range []string{"none", "query", "priority", "rate", "both"} {
		t.Run(failure, func(t *testing.T) {
			var existing windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION
			existing.BasicLimitInformation.LimitFlags = windows.JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE |
				windows.JOB_OBJECT_LIMIT_BREAKAWAY_OK | windows.JOB_OBJECT_LIMIT_AFFINITY
			existing.BasicLimitInformation.Affinity = 0x55
			existing.BasicLimitInformation.ActiveProcessLimit = 17
			priorityCalls, rateCalls := 0, 0
			plan := elasticQoSPlan{qosIdle, qosRateEnable | qosRateHardCap, 2500}
			err := applyElasticJobQoS(plan, func(out *windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				*out = existing
				if failure == "query" {
					return denied
				}
				return nil
			}, func(got windows.JOBOBJECT_EXTENDED_LIMIT_INFORMATION) error {
				priorityCalls++
				want := existing
				want.BasicLimitInformation.LimitFlags |= windows.JOB_OBJECT_LIMIT_PRIORITY_CLASS
				want.BasicLimitInformation.PriorityClass = qosIdle
				if got != want {
					t.Fatalf("limits = %+v, want %+v", got, want)
				}
				if failure == "priority" || failure == "both" {
					return denied
				}
				return nil
			}, func(got jobObjectCPURateControlInformation) error {
				rateCalls++
				if got.ControlFlags != plan.rateFlags || got.Value != plan.rateValue {
					t.Fatalf("rate = %+v", got)
				}
				if failure == "rate" || failure == "both" {
					return denied
				}
				return nil
			})
			wantPriorityCalls := 1
			if failure == "query" {
				wantPriorityCalls = 0
			}
			if priorityCalls != wantPriorityCalls || rateCalls != 1 || (err != nil) != (failure != "none") {
				t.Fatal(priorityCalls, rateCalls, err)
			}
			if err != nil && !errors.Is(err, denied) {
				t.Fatal(err)
			}
		})
	}
}

func TestElasticQoSClosedDomainDoesNotUseHandle(t *testing.T) {
	for _, d := range []*windowsDomain{{closed: true, job: windows.Handle(1)}, {}} {
		if err := d.applyElasticQoS(elasticQoSPlan{}); err != nil {
			t.Fatal(err)
		}
	}
}
