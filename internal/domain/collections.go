package domain

const (
	ExtractionMaxRecords       = 500
	ExtractionMaxExpectedCount = 10_000_000
)

// Extraction separates usable records from coverage evidence. A bounded
// traversal can reach its limit before it encounters the first text.
type Extraction struct {
	Records            []ResearchRecord
	OmittedByReadLimit bool
}

func NormalizeCollectionExpectedCount(count *int, reason string, queryKnown bool) (*int, string) {
	if !queryKnown && count != nil {
		return nil, reason + " Expected count is unavailable for mixed or unrecorded capture queries."
	}
	return count, reason
}
