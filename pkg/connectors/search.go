package connectors

import (
	"sort"
	"strings"
)

// SearchItem is a catalog entry matched by Search.
type SearchItem struct {
	Option
	// Text is everything the query is matched against (lowercased by Search).
	Text string
	// Rank breaks ties between equally good matches; higher sorts first.
	Rank int
}

// Search returns up to limit items whose Text contains every word of query
// (case-insensitive). Matches in the label rank above matches elsewhere.
func Search(items []SearchItem, query string, limit int) []Option {
	words := strings.Fields(strings.ToLower(query))
	type hit struct {
		o     Option
		score int
		rank  int
	}
	var hits []hit
	for _, it := range items {
		text := strings.ToLower(it.Text)
		label := strings.ToLower(it.Label)
		score, ok := 0, true
		for _, w := range words {
			if !strings.Contains(text, w) {
				ok = false
				break
			}
			if strings.Contains(label, w) {
				score++
			}
		}
		if ok {
			hits = append(hits, hit{it.Option, score, it.Rank})
		}
	}
	sort.SliceStable(hits, func(i, j int) bool {
		if hits[i].score != hits[j].score {
			return hits[i].score > hits[j].score
		}
		return hits[i].rank > hits[j].rank
	})
	if len(hits) > limit {
		hits = hits[:limit]
	}
	out := make([]Option, len(hits))
	for i, h := range hits {
		out[i] = h.o
	}
	return out
}
