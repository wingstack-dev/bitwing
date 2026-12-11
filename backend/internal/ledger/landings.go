package ledger

import (
	"context"
	"errors"
	"strings"

	"github.com/wingstack-dev/bitwing/backend/internal/work"
)

// LandingOps record commits that landed on a repository's default branch as
// evidence on the tickets they name. The caller reads the repository; the
// ledger keeps how far each repository has been read.
type LandingOps interface {
	// LandingCursor returns the commit a repository was last read through.
	LandingCursor(ctx context.Context, req LandingCursorRequest) (LandingCursorResponse, error)
	// RecordLandings records each commit on each ticket it names, moves triage
	// tickets to in_flight, and then remembers Tip as the repository's cursor.
	// A commit already recorded on a ticket is not recorded again.
	RecordLandings(ctx context.Context, req RecordLandingsRequest) (RecordLandingsResponse, error)
}

// LandingCursorRequest names the repository by the name its landings carry.
type LandingCursorRequest struct {
	Repository string `json:"repository"`
}

// LandingCursorResponse carries the remembered commit, empty before the first
// read.
type LandingCursorResponse struct {
	Commit string `json:"commit,omitempty"`
}

// LandedCommit is one commit and the ticket keys its message names.
type LandedCommit struct {
	Commit  string   `json:"commit"`
	Subject string   `json:"subject"`
	Tickets []string `json:"tickets"`
}

// RecordLandingsRequest carries the commits read, oldest first, and the commit
// they were read through. Empty Tip leaves the cursor untouched. When
// ExpectedCursor is non-nil, the cursor moves only if it still holds that value.
type RecordLandingsRequest struct {
	Repository     string         `json:"repository"`
	Tip            string         `json:"tip,omitempty"`
	ExpectedCursor *string        `json:"expected_cursor,omitempty"`
	Commits        []LandedCommit `json:"commits,omitempty"`
	Actor          string         `json:"actor,omitempty"`
}

// RecordLandingsResponse carries one result per ticket a commit names.
type RecordLandingsResponse struct {
	Results []work.LandingResult `json:"results,omitempty"`
}

func (l *Local) LandingCursor(ctx context.Context, req LandingCursorRequest) (LandingCursorResponse, error) {
	if strings.TrimSpace(req.Repository) == "" {
		return LandingCursorResponse{}, Invalid(errors.New("repository is required"))
	}
	commit, err := l.store.LandingCursor(ctx, req.Repository)
	if err != nil {
		return LandingCursorResponse{}, Fail(KindInternal, err)
	}
	return LandingCursorResponse{Commit: commit}, nil
}

func (l *Local) RecordLandings(ctx context.Context, req RecordLandingsRequest) (RecordLandingsResponse, error) {
	if strings.TrimSpace(req.Repository) == "" {
		return RecordLandingsResponse{}, Invalid(errors.New("repository is required"))
	}
	var out RecordLandingsResponse
	for _, c := range req.Commits {
		landing := work.Landing{Repository: req.Repository, Commit: c.Commit, Subject: c.Subject}
		for _, key := range c.Tickets {
			id, err := l.store.ResolveTicketKey(ctx, key)
			if err != nil {
				return out, Invalid(err)
			}
			result, err := l.store.RecordLanding(ctx, id, landing, req.Actor)
			if err != nil {
				return out, Fail(KindInternal, err)
			}
			out.Results = append(out.Results, result)
		}
	}
	// safety: the cursor moves only after every commit is recorded, so a failed
	// run is read again from the same place.
	if strings.TrimSpace(req.Tip) != "" {
		if err := l.store.AdvanceLandingCursor(ctx, req.Repository, req.Tip, req.ExpectedCursor); err != nil {
			return out, Fail(KindInternal, err)
		}
	}
	return out, nil
}

var _ LandingOps = (*Local)(nil)
