package engine

import (
	"regexp"
	"strings"

	"cairn/internal/store"
)

var tokenRegex = regexp.MustCompile(`[A-Za-z0-9]+`)

// ScoredHit represents a ranked note surfaced in the Horizon discovery pane or CLI query.
type ScoredHit struct {
	Note     store.Note `json:"note"`
	Category string     `json:"category"`
	Score    float64    `json:"score"`
}

// Engine executes Cairn's flat, deterministic SQLite FTS5 retrieval filter.
type Engine struct {
	Store *store.Store
}

// New creates a new retrieval Engine backed by st.
func New(st *store.Store) *Engine {
	return &Engine{Store: st}
}

// ExtractQueryTokens returns unique lowercased alphanumeric tokens (>= 2 chars, non-stopword).
func ExtractQueryTokens(raw string) []string {
	matches := tokenRegex.FindAllString(raw, -1)
	seen := make(map[string]bool, len(matches))
	tokens := make([]string, 0, len(matches))
	for _, m := range matches {
		lower := strings.ToLower(m)
		if len(lower) < 2 || isStopword(lower) || seen[lower] {
			continue
		}
		seen[lower] = true
		tokens = append(tokens, lower)
	}
	return tokens
}

// SanitizeFTSQuery extracts alphanumeric tokens (>= 2 chars) and joins them as prefix queries ("tok"*) with OR for FTS5.
func SanitizeFTSQuery(raw string) string {
	qTokens := ExtractQueryTokens(raw)
	if len(qTokens) == 0 {
		return ""
	}
	exprs := make([]string, 0, len(qTokens))
	for _, tok := range qTokens {
		exprs = append(exprs, `"`+tok+`"*`)
	}
	return strings.Join(exprs, " OR ")
}

func isStopword(tok string) bool {
	switch tok {
	case "an", "and", "are", "as", "at", "be", "by", "for", "from", "in", "into",
		"is", "it", "of", "on", "or", "that", "the", "to", "with":
		return true
	default:
		return false
	}
}

// QueryHorizon runs a flat, deterministic candidate filter.
// When queryText produces a non-empty FTS5 expression, it returns FTS5 BM25 matches
// ordered by lexical relevance (tie-broken by recency). When queryText is empty, it
// returns notes ordered by recency (created_at DESC, id ASC). Notes whose IDs appear
// in stackedIDs are excluded from the returned Horizon hits.
func (e *Engine) QueryHorizon(queryText string, stackedIDs []string, limit int) []ScoredHit {
	if limit <= 0 {
		limit = 8
	}

	stackedSet := make(map[string]bool, len(stackedIDs))
	for _, id := range stackedIDs {
		id = strings.TrimSpace(id)
		if id != "" {
			stackedSet[id] = true
		}
	}

	ftsExpr := SanitizeFTSQuery(queryText)
	if ftsExpr != "" {
		ftsHits, err := e.Store.SearchFTS(ftsExpr, limit+len(stackedSet))
		if err != nil || len(ftsHits) == 0 {
			return nil
		}
		out := make([]ScoredHit, 0, min(limit, len(ftsHits)))
		for _, note := range ftsHits {
			if stackedSet[note.ID] {
				continue
			}
			cat := "Direct Match"
			if note.IsMonolith {
				cat = "Monolith"
			}
			out = append(out, ScoredHit{
				Note:     note,
				Category: cat,
				Score:    note.BM25,
			})
			if len(out) >= limit {
				break
			}
		}
		return out
	}

	allNotes, err := e.Store.ListNotes()
	if err != nil || len(allNotes) == 0 {
		return nil
	}
	out := make([]ScoredHit, 0, min(limit, len(allNotes)))
	for _, note := range allNotes {
		if stackedSet[note.ID] {
			continue
		}
		cat := "Quarry"
		if note.IsMonolith {
			cat = "Monolith"
		}
		out = append(out, ScoredHit{
			Note:     note,
			Category: cat,
			Score:    0,
		})
		if len(out) >= limit {
			break
		}
	}
	return out
}
