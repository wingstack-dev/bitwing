package work

import (
	"context"
	"time"
)

// Brief is the high-level briefing composed from the activity log. It stores
// nothing of its own.
type Brief struct {
	Now      time.Time      `json:"now"`
	Segments []BriefSegment `json:"segments"`
}

// BriefSegment is a labeled time window of accomplishments, newest first. Empty
// windows are omitted.
type BriefSegment struct {
	Label   string          `json:"label"`
	Entries []ActivityEntry `json:"entries"`
}

// briefWindows are narrowest first; an entry lands in the first whose span
// covers its age. They are rolling durations, not calendar days, so the
// segmentation is timezone-independent.
var briefWindows = []struct {
	label string
	span  time.Duration
}{
	{"Last hour", time.Hour},
	{"Today", 24 * time.Hour},
	{"This week", 7 * 24 * time.Hour},
}

const briefEarlierLabel = "Earlier"

// Brief assembles the high-level briefing. The filter narrows the
// accomplishment stream exactly as ActivityLog does.
func (s *Store) Brief(ctx context.Context, f ActivityFilter) (Brief, error) {
	entries, err := s.ActivityLog(ctx, f)
	if err != nil {
		return Brief{}, err
	}
	now := time.Now()
	return Brief{Now: now, Segments: segmentByTime(entries, now)}, nil
}

// segmentByTime buckets entries, already newest-first, into the brief's windows,
// preserving order within each and dropping empty ones.
func segmentByTime(entries []ActivityEntry, now time.Time) []BriefSegment {
	buckets := map[string][]ActivityEntry{}
	for _, e := range entries {
		buckets[briefBucket(now.Sub(e.At))] = append(buckets[briefBucket(now.Sub(e.At))], e)
	}
	out := make([]BriefSegment, 0, len(briefWindows)+1)
	for _, w := range briefWindows {
		if rows := buckets[w.label]; len(rows) > 0 {
			out = append(out, BriefSegment{Label: w.label, Entries: rows})
		}
	}
	if rows := buckets[briefEarlierLabel]; len(rows) > 0 {
		out = append(out, BriefSegment{Label: briefEarlierLabel, Entries: rows})
	}
	return out
}

func briefBucket(age time.Duration) string {
	for _, w := range briefWindows {
		if age < w.span {
			return w.label
		}
	}
	return briefEarlierLabel
}
