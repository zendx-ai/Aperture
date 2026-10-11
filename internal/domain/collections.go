package domain

func NormalizeCollectionExpectedCount(count *int, reason string, queryKnown bool) (*int, string) {
	if !queryKnown && count != nil {
		return nil, reason + " Expected count is unavailable for mixed or unrecorded capture queries."
	}
	return count, reason
}
