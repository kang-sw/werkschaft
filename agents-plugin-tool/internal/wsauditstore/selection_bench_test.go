package wsauditstore

import "testing"

func BenchmarkRecordSelectionWindow(b *testing.B) {
	const occupancy = 128
	q := recordSelection{limits: WindowReadLimits{MaxRecords: occupancy}}
	defer q.clear()
	for i := 0; i < occupancy; i++ {
		q.add(recordRef{entry: eventIndex{offset: int64(i), size: 256}})
	}
	// One add evicts one ref: the fixture never grows with b.N. Use at least
	// -benchtime=2000x to expose repeated backing-storage replacement.
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		q.add(recordRef{entry: eventIndex{offset: int64(occupancy + i), size: 256}})
	}
	b.StopTimer()
	refs := q.list()
	if len(refs) != occupancy || refs[0].entry.offset != int64(b.N) || refs[occupancy-1].entry.offset != int64(occupancy+b.N-1) {
		b.Fatal("selection lost its fixed occupancy or FIFO order")
	}
	b.ReportMetric(occupancy, "records")
}
