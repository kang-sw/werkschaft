# Sweep 82 inventory reconciliation

Inspect inventory application and every writer mutation to establish when an unloaded, unscanned directory can change. Reconcile successful size results for the same still-unscanned entry after failed recovery, preserving guards for loaded, scanned, removed, or busy entries. Add a channel-gated regression using actual failed recovery and assert accounting before inventory completion. Run the required w5090 race tests twice and Windows vet, then commit only this plan and the focused implementation/test with the review followup resolved.
