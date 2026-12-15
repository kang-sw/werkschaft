package wsagent

import "testing"

func TestSessionMetaSteerLiveOverridesAndCatalogFallback(t *testing.T) {
	for _, backend := range []string{BackendClaude, BackendCodex, "unknown"} {
		for _, lead := range []bool{false, true} {
			r := &Runner{convs: map[string]*conv{}, opts: Options{Backends: BuiltinBackendRegistrations()}}
			c := &conv{rec: Record{ReplyID: "steer-meta", Backend: backend, Lead: lead}}
			r.convs[c.rec.ReplyID] = c
			meta, ok := r.SessionMeta(c.rec.ReplyID)
			if !ok {
				t.Fatal("missing metadata")
			}
			if backend == "unknown" {
				if meta.CanSteer != nil {
					t.Fatal("unknown catalog decided capability")
				}
			} else {
				role := RoleWorker
				if lead {
					role = RoleLead
				}
				want := r.opts.Backends[backend].Catalog.Resolve(role, "").Allows(ItemSteer)
				if meta.CanSteer == nil || *meta.CanSteer != want {
					t.Fatalf("%s lead=%v fallback=%v want=%v", backend, lead, meta.CanSteer, want)
				}
			}
			for _, grade := range []CapabilityGrade{GradeUnsupported, GradeNative} {
				c.caps = &Capabilities{Items: map[CapabilityItem]Capability{ItemSteer: {Grade: grade}}}
				got, _ := r.SessionMeta(c.rec.ReplyID)
				if got.CanSteer == nil || *got.CanSteer != (grade == GradeNative) {
					t.Fatalf("live %s override=%v", grade, got.CanSteer)
				}
			}
		}
	}
}
