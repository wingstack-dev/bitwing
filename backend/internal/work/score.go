package work

import (
	"fmt"
	"time"
)

// Score is a crude, additive, explainable priority score. It orders unranked
// tickets in the queue and never overrides a manual rank. Total is the sum
// of Terms.
type Score struct {
	Total int         `json:"total"`
	Terms []ScoreTerm `json:"terms"`
}

// ScoreTerm is one additive contribution to a Score, with a display label
// naming what earned it: a priority, an effort, or the highest-priority ticket
// this one blocks.
type ScoreTerm struct {
	Label  string `json:"label"`
	Points int    `json:"points"`
}

// ScoreTicket computes a ticket's advisory priority score from four additive
// terms: priority base, effort (smaller scores higher), elevation from each open
// ticket it blocks, and a due date as it nears. blocks is the set of tickets
// this ticket blocks (Store.Blocks); terminal ones do not count.
func ScoreTicket(t Ticket, blocks []Ticket, now time.Time) Score {
	var sc Score
	if p := priorityBasePoints(t.Priority); p != 0 {
		sc.Terms = append(sc.Terms, ScoreTerm{Label: "priority " + t.Priority, Points: p})
	}
	if e := effortPoints(t.Effort); e != 0 {
		sc.Terms = append(sc.Terms, ScoreTerm{Label: t.Effort, Points: e})
	}
	if p, label := dueSoonTerm(t.DueAt, now); p != 0 {
		sc.Terms = append(sc.Terms, ScoreTerm{Label: label, Points: p})
	}
	for _, b := range blocks {
		if b.Terminal() {
			continue
		}
		if bp := blockingPoints(b.Priority); bp != 0 {
			sc.Terms = append(sc.Terms, ScoreTerm{Label: fmt.Sprintf("blocks %s %s", b.Key, b.Priority), Points: bp})
		}
	}
	for _, term := range sc.Terms {
		sc.Total += term.Points
	}
	return sc
}

// P0 ranks len(Priorities), P3 ranks 1, an unknown priority 0.
func priorityRank(p string) int {
	for i, v := range Priorities {
		if v == p {
			return len(Priorities) - i
		}
	}
	return 0
}

// P0 8, P1 6, P2 4, P3 2.
func priorityBasePoints(p string) int {
	return 2 * priorityRank(p)
}

// Elevation a blocked ticket of priority p confers on its blocker: P0 5 to P3 2.
func blockingPoints(p string) int {
	if r := priorityRank(p); r != 0 {
		return r + 1
	}
	return 0
}

// DueSoonWindow is how many days ahead a due date starts scoring.
const DueSoonWindow = 7

// Ramps from 1 at the window edge, peaking once the date is reached or passed,
// so overdue outranks due-today, which outranks any future date.
func dueSoonTerm(due *time.Time, now time.Time) (int, string) {
	if due == nil {
		return 0, ""
	}
	days := dayDelta(*due, now)
	switch {
	case days < 0:
		return DueSoonWindow + 2, fmt.Sprintf("overdue %dd", -days)
	case days == 0:
		return DueSoonWindow + 1, "due today"
	case days <= DueSoonWindow:
		return DueSoonWindow + 1 - days, fmt.Sprintf("due in %dd", days)
	default:
		return 0, ""
	}
}

// Smaller effort scores higher: XS 3, S 2, M 1, L, XL and unestimated 0.
func effortPoints(e string) int {
	for i, v := range Efforts {
		if v == e {
			if pts := 3 - i; pts > 0 {
				return pts
			}
			return 0
		}
	}
	return 0
}
