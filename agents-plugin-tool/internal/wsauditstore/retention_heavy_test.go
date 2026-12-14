//go:build heavy

package wsauditstore

import "testing"

// Full-scale retention stress fixtures (production-clamped caps, 60 KiB to
// 256 KiB bodies). The default lane runs each body at a quarter scale as
// <Name>Small in retention_test.go.

func TestSessionCapDropsOldestWholeSegments(t *testing.T) {
	testSessionCapDropsOldestWholeSegments(t, fullStress)
}

func TestTotalCapEvictsWholeRingsLeastRecentlyUsed(t *testing.T) {
	testTotalCapEvictsWholeRingsLeastRecentlyUsed(t, fullStress)
}

func TestTotalCapEvictsActiveRingLastKeepingNewest(t *testing.T) {
	testTotalCapEvictsActiveRingLastKeepingNewest(t, fullStress)
}

func TestFailedEvictionsReportAndKeepTheirAccounting(t *testing.T) {
	testFailedEvictionsReportAndKeepTheirAccounting(t, fullStress)
}

func TestNewerFormatRingIsNeverAgedOutOrEvicted(t *testing.T) {
	testNewerFormatRingIsNeverAgedOutOrEvicted(t, fullStress)
}

func TestActiveRingTrimsItselfBeforeEvictingOthers(t *testing.T) {
	testActiveRingTrimsItselfBeforeEvictingOthers(t, fullStress)
}

func TestOpenEnforcesLoweredCaps(t *testing.T) { testOpenEnforcesLoweredCaps(t, fullStress) }

func TestEvictedUnloadedRingKeepsItsFinalizedState(t *testing.T) {
	testEvictedUnloadedRingKeepsItsFinalizedState(t, fullStress)
}

func TestColdEvictionSkipsATornNewestHeader(t *testing.T) {
	testColdEvictionSkipsATornNewestHeader(t, fullStress)
}

func TestColdEvictionPersistsStateBeforeDeleting(t *testing.T) {
	testColdEvictionPersistsStateBeforeDeleting(t, fullStress)
}

func TestColdEvictionThatLeavesASegmentKeepsItsEvents(t *testing.T) {
	testColdEvictionThatLeavesASegmentKeepsItsEvents(t, fullStress)
}

func TestColdEvictionFailsClosedOnAnUnreadableTailSegment(t *testing.T) {
	testColdEvictionFailsClosedOnAnUnreadableTailSegment(t, fullStress)
}

func TestStartupTrimKeepsTheNewestSegmentWithAHeader(t *testing.T) {
	testStartupTrimKeepsTheNewestSegmentWithAHeader(t, fullStress)
}

func TestCappedRotationKeepsTheOldHeaderUntilTheNewOneLands(t *testing.T) {
	testCappedRotationKeepsTheOldHeaderUntilTheNewOneLands(t, fullStress)
}

func TestLoadedTrimPersistsStateWhenTheNewestSegmentHasNoHeader(t *testing.T) {
	testLoadedTrimPersistsStateWhenTheNewestSegmentHasNoHeader(t, fullStress)
}
