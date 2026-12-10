package wswhiteboard

// Item pagination and the output byte cap of whiteboard.query.
//
// offset/limit slice the globally ID-ascending list of matching items; the
// slice renders under the usual grouping (topics in first-item order, items in
// ID order). max_bytes bounds every non-direct output, footer lines included;
// direct panel/entry fetches stay verbatim and uncapped.
const (
	DefaultQueryLimit    = 20
	MaxQueryLimit        = 100
	DefaultQueryMaxBytes = 16384
	MinQueryMaxBytes     = 1024
	MaxQueryMaxBytes     = 65536
)

// QueryOutput is a formatted query result. Text never exceeds the result's
// byte cap unless it is a direct panel/entry fetch. PrintedIDs lists, in ID
// order, the items whose whole title line Text carries; an item the cap cut
// before its title line ended is not among them.
type QueryOutput struct {
	Text       string
	PrintedIDs []int
}

// FormatQueryOutput formats r under its byte cap and reports the items it
// printed.
func FormatQueryOutput(r QueryResult) QueryOutput {
	if r.Mode != "" {
		return QueryOutput{Text: formatEntryQuery(r)}
	}
	var ids []int
	for _, t := range r.Topics {
		for _, item := range t.Items {
			ids = append(ids, item.ID)
		}
	}
	return QueryOutput{Text: formatItemQuery(r), PrintedIDs: ids}
}

// queryMaxBytes is r's effective byte cap.
func queryMaxBytes(r QueryResult) int {
	if r.MaxBytes <= 0 {
		return DefaultQueryMaxBytes
	}
	return r.MaxBytes
}
