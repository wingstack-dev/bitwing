package work

import (
	"context"
	"errors"
	"testing"
)

// The finding, activity and chore routes read a missing record off a sentinel,
// so every read they reach carries one and keeps the message it always printed.
func TestAMissingRecordCarriesItsSentinel(t *testing.T) {
	ctx := context.Background()
	s := openTestStore(t)

	for name, call := range map[string]struct {
		run      func() error
		sentinel error
		message  string
	}{
		"get finding": {
			run:      func() error { _, err := s.GetFinding(ctx, 4242); return err },
			sentinel: ErrFindingNotFound,
			message:  "finding 4242 not found",
		},
		"promote finding": {
			run:      func() error { _, _, err := s.PromoteFindingToTicket(ctx, 4242, "", "", false); return err },
			sentinel: ErrFindingNotFound,
			message:  "finding 4242 not found",
		},
		"dismiss finding": {
			run:      func() error { _, err := s.DismissFinding(ctx, 4242, "stale"); return err },
			sentinel: ErrFindingNotFound,
			message:  "finding 4242 not found",
		},
		"get chore": {
			run:      func() error { _, err := s.GetChore(ctx, "nobody"); return err },
			sentinel: ErrChoreNotFound,
			message:  `chore "nobody" not found`,
		},
		"claim chore": {
			run:      func() error { _, err := s.ClaimChore(ctx, "nobody", "agent"); return err },
			sentinel: ErrChoreNotFound,
			message:  `chore "nobody" not found`,
		},
		"get chore run": {
			run:      func() error { _, err := s.GetChoreRun(ctx, 4242); return err },
			sentinel: ErrChoreRunNotFound,
			message:  "chore run 4242 not found",
		},
		"describe chore outcome": {
			run:      func() error { _, err := s.DescribeChoreOutcome(ctx, 4242); return err },
			sentinel: ErrChoreRunNotFound,
			message:  "chore run 4242 not found",
		},
		"deliver chore outcome": {
			run: func() error {
				_, err := s.DeliverChoreOutcome(ctx, ChoreOutcomeEnvelope{Version: ChoreOutcomeEnvelopeVersion, RunID: 4242})
				return err
			},
			sentinel: ErrChoreRunNotFound,
			message:  "chore run 4242 not found",
		},
		"record activity against a missing ticket": {
			run: func() error {
				_, err := s.RecordActivity(ctx, Activity{Message: "a note", Ticket: "BW-424242"})
				return err
			},
			sentinel: ErrTicketNotFound,
			message:  "ticket BW-424242 not found",
		},
	} {
		t.Run(name, func(t *testing.T) {
			err := call.run()
			if !errors.Is(err, call.sentinel) {
				t.Fatalf("error %v does not match %v", err, call.sentinel)
			}
			if err.Error() != call.message {
				t.Errorf("message = %q, want %q", err.Error(), call.message)
			}
		})
	}
}
