package work

import (
	"context"
	"sort"
	"time"
)

const (
	TimelineEvent    = "event"
	TimelineComment  = "comment"
	TimelineFinding  = "finding"
	TimelineActivity = "activity"
	TimelineStage    = "delivery_stage"
)

type TimelineEntry struct {
	Kind  string    `json:"kind"`
	Phase string    `json:"phase,omitempty"`
	At    time.Time `json:"at"`
	Actor string    `json:"actor,omitempty"`

	Event    *TicketEvent      `json:"event,omitempty"`
	Comment  *Comment          `json:"comment,omitempty"`
	Finding  *Finding          `json:"finding,omitempty"`
	Activity *Activity         `json:"activity,omitempty"`
	Stage    *DeliveryStageRun `json:"delivery_stage,omitempty"`
}

// TicketTimeline assembles the durable facts attached to a ticket.
func (s *Store) TicketTimeline(ctx context.Context, ticketID int64) ([]TimelineEntry, error) {
	if _, err := s.GetTicket(ctx, ticketID); err != nil {
		return nil, err
	}
	events, err := s.ListTicketEvents(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	comments, err := s.ListComments(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	findings, err := s.ListFindings(ctx, FindingFilter{Ticket: TicketKey(ticketID), All: true})
	if err != nil {
		return nil, err
	}
	activities, err := s.ActivitiesForTicket(ctx, ticketID)
	if err != nil {
		return nil, err
	}
	stages, err := s.ListDeliveryStageRuns(ctx, ticketID)
	if err != nil {
		return nil, err
	}

	entries := make([]TimelineEntry, 0, len(events)+len(comments)+len(findings)+len(activities)+len(stages)*2)
	for i := range events {
		entries = append(entries, TimelineEntry{Kind: TimelineEvent, At: events[i].CreatedAt, Actor: events[i].Actor, Event: &events[i]})
	}
	for i := range comments {
		entries = append(entries, TimelineEntry{Kind: TimelineComment, At: comments[i].CreatedAt, Actor: comments[i].Author, Comment: &comments[i]})
	}
	for i := range findings {
		entries = append(entries, TimelineEntry{Kind: TimelineFinding, At: findings[i].FirstSeen, Actor: findings[i].Actor, Finding: &findings[i]})
	}
	for i := range activities {
		entries = append(entries, TimelineEntry{Kind: TimelineActivity, At: activities[i].CreatedAt, Actor: activities[i].Actor, Activity: &activities[i]})
	}
	for i := range stages {
		entries = append(entries, TimelineEntry{Kind: TimelineStage, Phase: "started", At: stages[i].StartedAt, Actor: stages[i].Holder, Stage: &stages[i]})
		if stages[i].CompletedAt != nil {
			entries = append(entries, TimelineEntry{Kind: TimelineStage, Phase: stages[i].Outcome, At: *stages[i].CompletedAt, Actor: stages[i].Holder, Stage: &stages[i]})
		}
	}
	sort.SliceStable(entries, func(i, j int) bool {
		if entries[i].At.Equal(entries[j].At) {
			return timelineOrder(entries[i].Kind) < timelineOrder(entries[j].Kind)
		}
		return entries[i].At.Before(entries[j].At)
	})
	return entries, nil
}

func timelineOrder(kind string) int {
	switch kind {
	case TimelineEvent:
		return 0
	case TimelineComment:
		return 1
	case TimelineFinding:
		return 2
	case TimelineActivity:
		return 3
	case TimelineStage:
		return 4
	default:
		return 5
	}
}
