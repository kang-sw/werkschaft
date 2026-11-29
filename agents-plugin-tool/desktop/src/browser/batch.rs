// Coalescing of the worker's queued jobs. The dashboard re-places a child on
// every animation frame while a card moves or the window resizes, so placement
// requests (`SetBounds`, `SetVisible`) can pile up faster than the worker
// applies them, each a main-thread round trip. Drained in one batch, only the
// latest bounds and the latest visibility of each child are applied.
//
// A structural job of a child (navigate, history, reload, close) is a fence for
// that child, and opening one (which may evict another) or closing them all is
// one for every child: no
// placement moves across a fence, so a placement meant for one child is never
// applied to the next one under the same id, nor before the child exists.
// Other jobs (the engine's own reports) keep their place and fence nothing.
//
// A child's surviving placement stands at the place of its latest request,
// as one adjacent pair: the bounds before a show, so the child never flashes
// at its old place, and the hide before the bounds, so a shown child is never
// moved only to be hidden.

use std::collections::HashMap;

/// What a queued job is to the coalescing.
#[derive(Debug, Clone, PartialEq, Eq)]
pub enum Slot {
    /// A new rectangle for the child `id`.
    Bounds(String),
    /// Shows or hides the child `id`.
    Visible(String, bool),
    /// A structural job of the child `id`.
    Fence(String),
    /// A structural job of every child.
    FenceAll,
    /// Neither: kept in its place.
    Free,
}

/// The indices of a child's pending placements in the batch being built.
#[derive(Default)]
struct Pending {
    bounds: Option<usize>,
    visible: Option<usize>,
}

/// Drops every placement a later one of the same child supersedes, keeping the
/// order of everything else. `slot` classifies a job.
pub fn coalesce<T>(jobs: Vec<T>, slot: impl Fn(&T) -> Slot) -> Vec<T> {
    if jobs.len() < 2 {
        return jobs;
    }
    let mut out: Vec<Option<T>> = Vec::with_capacity(jobs.len());
    let mut open: HashMap<String, Pending> = HashMap::new();
    for job in jobs {
        let (id, is_bounds) = match slot(&job) {
            Slot::Bounds(id) => (id, true),
            Slot::Visible(id, _) => (id, false),
            Slot::Fence(id) => {
                open.remove(&id);
                out.push(Some(job));
                continue;
            }
            Slot::FenceAll => {
                open.clear();
                out.push(Some(job));
                continue;
            }
            Slot::Free => {
                out.push(Some(job));
                continue;
            }
        };
        let pending = open.entry(id).or_default();
        let mut bounds = pending.bounds.take().and_then(|at| out[at].take());
        let mut visible = pending.visible.take().and_then(|at| out[at].take());
        if is_bounds {
            bounds = Some(job);
        } else {
            visible = Some(job);
        }
        let hiding = visible
            .as_ref()
            .is_some_and(|job| matches!(slot(job), Slot::Visible(_, false)));
        let order = if hiding {
            [(false, visible), (true, bounds)]
        } else {
            [(true, bounds), (false, visible)]
        };
        for (is_bounds, job) in order {
            let Some(job) = job else { continue };
            let at = out.len();
            out.push(Some(job));
            if is_bounds {
                pending.bounds = Some(at);
            } else {
                pending.visible = Some(at);
            }
        }
    }
    out.into_iter().flatten().collect()
}

/// The visibility to apply to a child the dashboard wants `want`, given the
/// one last applied (`None` before the first): `None` when nothing changes, so
/// a child already shown is not shown again on every new rectangle.
pub fn visibility_change(last: Option<bool>, want: bool) -> Option<bool> {
    (last != Some(want)).then_some(want)
}

#[cfg(test)]
mod tests {
    use super::*;

    #[derive(Debug, Clone, PartialEq)]
    enum J {
        B(&'static str, u32),
        V(&'static str, bool),
        Nav(&'static str),
        All,
        Seen(&'static str),
    }

    fn slot(job: &J) -> Slot {
        match job {
            J::B(id, _) => Slot::Bounds((*id).into()),
            J::V(id, on) => Slot::Visible((*id).into(), *on),
            J::Nav(id) => Slot::Fence((*id).into()),
            J::All => Slot::FenceAll,
            J::Seen(_) => Slot::Free,
        }
    }

    fn run(jobs: &[J]) -> Vec<J> {
        coalesce(jobs.to_vec(), slot)
    }

    #[test]
    fn a_burst_of_rectangles_applies_only_the_latest() {
        let jobs: Vec<J> = (0..60).map(|n| J::B("a", n)).collect();
        assert_eq!(run(&jobs), [J::B("a", 59)]);
        assert_eq!(run(&[J::V("a", false), J::V("a", true), J::V("a", false)]), [J::V("a", false)]);
        assert_eq!(run(&[]), []);
        assert_eq!(run(&[J::B("a", 1)]), [J::B("a", 1)]);
    }

    #[test]
    fn each_child_keeps_its_own_latest_placement() {
        let got = run(&[J::B("a", 1), J::B("b", 1), J::B("a", 2), J::V("b", false), J::B("b", 2)]);
        assert_eq!(got, [J::B("a", 2), J::V("b", false), J::B("b", 2)]);
    }

    #[test]
    fn a_show_follows_its_bounds_and_a_hide_comes_before_them() {
        // Hidden, moved, shown: the move lands before the show.
        assert_eq!(run(&[J::V("a", true), J::B("a", 2)]), [J::B("a", 2), J::V("a", true)]);
        assert_eq!(run(&[J::V("a", false), J::B("a", 2), J::V("a", true)]), [J::B("a", 2), J::V("a", true)]);
        // Moved, then hidden: the hide first, then the rectangle, never a visible move.
        assert_eq!(run(&[J::B("a", 2), J::V("a", false)]), [J::V("a", false), J::B("a", 2)]);
        assert_eq!(run(&[J::V("a", false), J::B("a", 3)]), [J::V("a", false), J::B("a", 3)]);
    }

    #[test]
    fn no_placement_crosses_a_structural_job() {
        let got = run(&[J::B("a", 1), J::V("a", true), J::Nav("a"), J::B("a", 2), J::B("a", 3)]);
        assert_eq!(got, [J::B("a", 1), J::V("a", true), J::Nav("a"), J::B("a", 3)]);
        // Closing every child fences them all.
        let got = run(&[J::B("a", 1), J::B("b", 1), J::All, J::B("a", 2), J::B("b", 2)]);
        assert_eq!(got, [J::B("a", 1), J::B("b", 1), J::All, J::B("a", 2), J::B("b", 2)]);
        // Another child's structural job fences only that child.
        let got = run(&[J::B("a", 1), J::Nav("b"), J::B("a", 2)]);
        assert_eq!(got, [J::Nav("b"), J::B("a", 2)]);
    }

    // An open evicts the least recently used child and every placement touches
    // its child, so the order of the two decides who is evicted.
    #[test]
    fn a_global_fence_keeps_every_childs_placement_before_it() {
        let got = run(&[J::V("a", true), J::All, J::B("a", 1)]);
        assert_eq!(got, [J::V("a", true), J::All, J::B("a", 1)]);
        let got = run(&[J::B("a", 1), J::V("a", true), J::All, J::B("a", 2), J::V("a", true)]);
        assert_eq!(got, [J::B("a", 1), J::V("a", true), J::All, J::B("a", 2), J::V("a", true)]);
    }

    #[test]
    fn the_engines_reports_keep_their_place_and_fence_nothing() {
        let got = run(&[J::B("a", 1), J::Seen("a"), J::B("a", 2), J::Seen("b")]);
        assert_eq!(got, [J::Seen("a"), J::B("a", 2), J::Seen("b")]);
    }

    #[test]
    fn a_visibility_already_applied_is_not_applied_again() {
        assert_eq!(visibility_change(None, true), Some(true), "the first apply always runs");
        assert_eq!(visibility_change(None, false), Some(false));
        assert_eq!(visibility_change(Some(true), true), None, "a new rectangle of a shown child");
        assert_eq!(visibility_change(Some(false), false), None);
        assert_eq!(visibility_change(Some(true), false), Some(false));
        assert_eq!(visibility_change(Some(false), true), Some(true));
    }
}
