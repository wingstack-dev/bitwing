package work

import "context"

// LatestReport returns the most recent closing report on a ticket, groomed into
// typed sections. The boolean is false when the ticket has no closing report yet.
func (s *Store) LatestReport(ctx context.Context, id int64) (TicketReport, bool, error) {
	comments, err := s.ListComments(ctx, id)
	if err != nil {
		return TicketReport{}, false, err
	}
	for i := len(comments) - 1; i >= 0; i-- {
		c := comments[i]
		if !IsFinishReport(c.Body) {
			continue
		}
		sections := ParseDocSections(c.Body)
		out := map[string]string{}
		for _, name := range FinishSectionOrder() {
			if v, ok := sections.Get(name); ok {
				out[name] = v
			}
		}
		return TicketReport{
			Ticket: c.TicketKey, Author: c.Author, CreatedAt: c.CreatedAt, Sections: out,
		}, true, nil
	}
	return TicketReport{}, false, nil
}
