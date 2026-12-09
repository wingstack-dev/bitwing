package work

import "context"

type SearchResults struct {
	Tickets []Ticket `json:"tickets"`
}

// Search runs one case-insensitive plaintext query across tickets.
func (s *Store) Search(ctx context.Context, query string) (SearchResults, error) {
	tickets, err := s.ListTickets(ctx, TicketFilter{Query: query, All: true, Snooze: SnoozeAll})
	if err != nil {
		return SearchResults{}, err
	}
	return SearchResults{Tickets: tickets}, nil
}
