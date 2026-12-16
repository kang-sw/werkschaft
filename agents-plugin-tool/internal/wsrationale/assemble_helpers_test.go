package wsrationale

import "context"

// testAssemble runs assemble on a background context for in-memory fixtures,
// where cancellation cannot occur; any error is a test-harness bug.
func testAssemble(records []Record, opts Options, since, until string) Result {
	res, err := assemble(context.Background(), records, opts, since, until)
	if err != nil {
		panic(err)
	}
	return res
}

// testBuildRecords runs buildRecords on a background context for in-memory
// fixtures; any error is a test-harness bug.
func testBuildRecords(commits []rawCommit, tickets []rawTicket) []Record {
	records, err := buildRecords(context.Background(), commits, tickets)
	if err != nil {
		panic(err)
	}
	return records
}
