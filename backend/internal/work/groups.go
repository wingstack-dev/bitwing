package work

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	GroupTriage    = "triage"
	GroupReady     = "ready"
	GroupInFlight  = "in_flight"
	GroupDone      = "done"
	GroupCancelled = "cancelled"
)

var GroupStatuses = []string{GroupTriage, GroupReady, GroupInFlight, GroupDone, GroupCancelled}

// ErrGroupNotFound reports that a group id names no row. Like
// ErrTicketNotFound its text is the tail of the message that wraps it.
var ErrGroupNotFound = errors.New("not found")

// Group is a nestable collection.
type Group struct {
	SnoozedUntil          *time.Time `json:"snoozed_until,omitempty"`
	EffectiveSnoozedUntil *time.Time `json:"effective_snoozed_until,omitempty"`
	SnoozedByGroup        string     `json:"snoozed_by_group,omitempty"`
	ID                    int64      `json:"-"`
	Key                   string     `json:"id"`
	ParentKey             string     `json:"parent,omitempty"`
	ParentID              int64      `json:"-"`
	Title                 string     `json:"title"`
	Description           string     `json:"description,omitempty"`
	Status                string     `json:"status"`
	Repo                  string     `json:"repo,omitempty"`
	Labels                []string   `json:"labels,omitempty"`
	CreatedAt             time.Time  `json:"created_at"`
	UpdatedAt             time.Time  `json:"updated_at"`
}

type GroupNode struct {
	Group
	Complete bool        `json:"complete"`
	Tickets  []Ticket    `json:"tickets,omitempty"`
	Groups   []GroupNode `json:"groups,omitempty"`
}

func GroupKey(id int64) string { return fmt.Sprintf("G-%d", id) }

func ParseGroupKey(value string) (int64, error) {
	trimmed := strings.TrimPrefix(strings.ToUpper(strings.TrimSpace(value)), "G-")
	id, err := strconv.ParseInt(trimmed, 10, 64)
	if err != nil || id <= 0 {
		return 0, fmt.Errorf("invalid group id %q: expected G-<n> or <n>", value)
	}
	return id, nil
}

func (group *Group) fill() {
	group.Key = GroupKey(group.ID)
	if group.ParentID > 0 {
		group.ParentKey = GroupKey(group.ParentID)
	}
}

func (s *Store) CreateGroup(ctx context.Context, group Group) (Group, error) {
	if strings.TrimSpace(group.Title) == "" {
		return Group{}, errors.New("group title is required")
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return Group{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var parent any
	if group.ParentID > 0 {
		var parentRepo string
		if err := tx.QueryRowContext(ctx, `SELECT repo FROM groups WHERE id = ?`, group.ParentID).Scan(&parentRepo); errors.Is(err, sql.ErrNoRows) {
			return Group{}, fmt.Errorf("group %s %w", GroupKey(group.ParentID), ErrGroupNotFound)
		} else if err != nil {
			return Group{}, err
		}
		if group.Repo == "" {
			group.Repo = parentRepo
		}
		parent = group.ParentID
	}
	stamp := now()
	result, err := tx.ExecContext(ctx,
		`INSERT INTO groups (parent_id, title, description, status, repo, created_at, updated_at)
		 VALUES (?, ?, ?, ?, ?, ?, ?)`,
		parent, group.Title, group.Description, GroupTriage, group.Repo, stamp, stamp)
	if err != nil {
		return Group{}, err
	}
	id, err := result.LastInsertId()
	if err != nil {
		return Group{}, err
	}
	for _, label := range group.Labels {
		label = strings.TrimSpace(strings.ToLower(label))
		if label == "" {
			continue
		}
		if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO group_labels (group_id, label) VALUES (?, ?)`, id, label); err != nil {
			return Group{}, err
		}
	}
	if err := tx.Commit(); err != nil {
		return Group{}, err
	}
	return s.GetGroup(ctx, id)
}

// GroupUpdate carries partial edits; nil fields are left unchanged and a
// non-nil Labels replaces the full set. Status is independent of member completion.
type GroupUpdate struct {
	Status      *string
	Title       *string
	Description *string
	Repo        *string
	Labels      *[]string
}

func (s *Store) UpdateGroup(ctx context.Context, id int64, u GroupUpdate) (Group, error) {
	if u.Title != nil {
		if strings.TrimSpace(*u.Title) == "" {
			return Group{}, errors.New("group title is required")
		}
	}
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return Group{}, err
	}
	defer func() { _ = tx.Rollback() }()
	var present int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM groups WHERE id = ?`, id).Scan(&present); errors.Is(err, sql.ErrNoRows) {
		return Group{}, fmt.Errorf("group %s %w", GroupKey(id), ErrGroupNotFound)
	} else if err != nil {
		return Group{}, err
	}
	sets := []string{}
	args := []any{}
	if u.Status != nil {
		if err := validateOneOf("group status", *u.Status, GroupStatuses); err != nil {
			return Group{}, err
		}
		sets = append(sets, "status = ?", "snoozed_until = NULL")
		args = append(args, *u.Status)
	}
	if u.Title != nil {
		sets = append(sets, "title = ?")
		args = append(args, *u.Title)
	}
	if u.Description != nil {
		sets = append(sets, "description = ?")
		args = append(args, *u.Description)
	}
	if u.Repo != nil {
		sets = append(sets, "repo = ?")
		args = append(args, strings.TrimSpace(*u.Repo))
	}
	if len(sets) > 0 || u.Labels != nil {
		sets = append(sets, "updated_at = ?")
		args = append(args, now(), id)
		if _, err := tx.ExecContext(ctx, `UPDATE groups SET `+strings.Join(sets, ", ")+` WHERE id = ?`, args...); err != nil {
			return Group{}, err
		}
	}
	if u.Labels != nil {
		if _, err := tx.ExecContext(ctx, `DELETE FROM group_labels WHERE group_id = ?`, id); err != nil {
			return Group{}, err
		}
		for _, label := range *u.Labels {
			label = strings.TrimSpace(strings.ToLower(label))
			if label == "" {
				continue
			}
			if _, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO group_labels (group_id, label) VALUES (?, ?)`, id, label); err != nil {
				return Group{}, err
			}
		}
	}
	if err := tx.Commit(); err != nil {
		return Group{}, err
	}
	return s.GetGroup(ctx, id)
}

const groupColumns = `g.id,g.parent_id,g.title,g.description,g.status,g.repo,g.created_at,g.updated_at,g.snoozed_until,sd.effective_until,sd.source_id`

func scanGroupAt(row rowScanner, at time.Time) (Group, error) {
	var group Group
	var parent, source sql.NullInt64
	var own, effective sql.NullString
	var created, updated string
	if err := row.Scan(&group.ID, &parent, &group.Title, &group.Description, &group.Status, &group.Repo, &created, &updated, &own, &effective, &source); err != nil {
		return group, err
	}
	group.ParentID = parent.Int64
	group.CreatedAt, group.UpdatedAt = parseTime(created), parseTime(updated)
	group.SnoozedUntil = parseTimestampColumn(own.String)
	group.EffectiveSnoozedUntil = futureSnooze(effective, at)
	if source.Valid && source.Int64 != group.ID && group.EffectiveSnoozedUntil != nil {
		group.SnoozedByGroup = GroupKey(source.Int64)
	}
	group.fill()
	return group, nil
}

func (s *Store) GetGroup(ctx context.Context, id int64) (Group, error) {
	group, err := scanGroupAt(s.db.QueryRowContext(ctx, `SELECT `+groupColumns+` FROM groups g LEFT JOIN group_snooze_dates sd ON sd.id=g.id WHERE g.id=?`, id), time.Now())
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, fmt.Errorf("group %s %w", GroupKey(id), ErrGroupNotFound)
	}
	if err != nil {
		return Group{}, err
	}
	rows, err := s.db.QueryContext(ctx, `SELECT label FROM group_labels WHERE group_id=? ORDER BY label`, id)
	if err != nil {
		return Group{}, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var label string
		if err := rows.Scan(&label); err != nil {
			return Group{}, err
		}
		group.Labels = append(group.Labels, label)
	}
	return group, rows.Err()
}

func (s *Store) ListGroups(ctx context.Context) ([]Group, error) {
	return s.listGroupsAt(ctx, time.Now())
}

func (s *Store) listGroupsAt(ctx context.Context, at time.Time) ([]Group, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT `+groupColumns+` FROM groups g LEFT JOIN group_snooze_dates sd ON sd.id=g.id ORDER BY g.parent_id IS NOT NULL,g.id`)
	if err != nil {
		return nil, err
	}
	groups := []Group{}
	byID := map[int64]int{}
	for rows.Next() {
		group, err := scanGroupAt(rows, at)
		if err != nil {
			_ = rows.Close()
			return nil, err
		}
		byID[group.ID] = len(groups)
		groups = append(groups, group)
	}
	if err := rows.Err(); err != nil {
		_ = rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	rows, err = s.db.QueryContext(ctx, `SELECT group_id,label FROM group_labels ORDER BY group_id,label`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int64
		var label string
		if err := rows.Scan(&id, &label); err != nil {
			return nil, err
		}
		if index, ok := byID[id]; ok {
			groups[index].Labels = append(groups[index].Labels, label)
		}
	}
	return groups, rows.Err()
}

func (s *Store) GroupChain(ctx context.Context, id int64) ([]Group, error) {
	var chain []Group
	seen := map[int64]bool{}
	for id > 0 {
		if seen[id] {
			return nil, fmt.Errorf("group parent cycle detected at %s", GroupKey(id))
		}
		seen[id] = true
		group, err := s.GetGroup(ctx, id)
		if err != nil {
			return nil, err
		}
		chain = append([]Group{group}, chain...)
		id = group.ParentID
	}
	return chain, nil
}

func (s *Store) AddTicketToGroup(ctx context.Context, groupID, ticketID int64, actor string) error {
	return s.UpdateGroupTickets(ctx, groupID, []int64{ticketID}, nil, actor)
}

func (s *Store) RemoveTicketFromGroup(ctx context.Context, ticketID int64, actor string) error {
	var groupID sql.NullInt64
	if err := s.db.QueryRowContext(ctx, `SELECT group_id FROM tickets WHERE id = ?`, ticketID).Scan(&groupID); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("ticket %s %w", TicketKey(ticketID), ErrTicketNotFound)
	} else if err != nil {
		return err
	}
	if !groupID.Valid {
		return nil
	}
	return s.UpdateGroupTickets(ctx, groupID.Int64, nil, []int64{ticketID}, actor)
}

// UpdateGroupTickets applies one membership edit as a unit. Removals are scoped
// to groupID so a request against one group cannot detach another group's work.
func (s *Store) UpdateGroupTickets(ctx context.Context, groupID int64, addIDs, removeIDs []int64, actor string) error {
	tx, err := s.beginWrite(ctx)
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }()

	var present int
	if err := tx.QueryRowContext(ctx, `SELECT 1 FROM groups WHERE id = ?`, groupID).Scan(&present); errors.Is(err, sql.ErrNoRows) {
		return fmt.Errorf("group %s %w", GroupKey(groupID), ErrGroupNotFound)
	} else if err != nil {
		return err
	}

	adds := make(map[int64]bool, len(addIDs))
	for _, id := range addIDs {
		if adds[id] {
			continue
		}
		adds[id] = true
	}
	removes := make(map[int64]bool, len(removeIDs))
	for _, id := range removeIDs {
		if adds[id] {
			return fmt.Errorf("ticket %s cannot be added and removed in one request", TicketKey(id))
		}
		removes[id] = true
	}

	current := make(map[int64]sql.NullInt64, len(adds)+len(removes))
	for id := range adds {
		var group sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT group_id FROM tickets WHERE id = ?`, id).Scan(&group); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("ticket %s %w", TicketKey(id), ErrTicketNotFound)
		} else if err != nil {
			return err
		}
		current[id] = group
	}
	for id := range removes {
		var group sql.NullInt64
		if err := tx.QueryRowContext(ctx, `SELECT group_id FROM tickets WHERE id = ?`, id).Scan(&group); errors.Is(err, sql.ErrNoRows) {
			return fmt.Errorf("ticket %s %w", TicketKey(id), ErrTicketNotFound)
		} else if err != nil {
			return err
		}
		if !group.Valid || group.Int64 != groupID {
			return fmt.Errorf("ticket %s is not in group %s", TicketKey(id), GroupKey(groupID))
		}
		current[id] = group
	}

	ts := now()
	for id := range adds {
		previous := current[id]
		if previous.Valid && previous.Int64 == groupID {
			continue
		}
		if _, err := tx.ExecContext(ctx, `UPDATE tickets SET group_id = ?, updated_at = ? WHERE id = ?`, groupID, ts, id); err != nil {
			return err
		}
		from := ""
		if previous.Valid {
			from = GroupKey(previous.Int64)
		}
		if err := recordEventWith(ctx, tx, id, EventGroup, from, GroupKey(groupID), actor, ""); err != nil {
			return err
		}
	}
	for id := range removes {
		if _, err := tx.ExecContext(ctx, `UPDATE tickets SET group_id = NULL, updated_at = ? WHERE id = ? AND group_id = ?`, ts, id, groupID); err != nil {
			return err
		}
		if err := recordEventWith(ctx, tx, id, EventGroup, GroupKey(groupID), "", actor, ""); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func (s *Store) TicketGroup(ctx context.Context, ticketID int64) (Group, error) {
	var groupID sql.NullInt64
	err := s.db.QueryRowContext(ctx, `SELECT group_id FROM tickets WHERE id = ?`, ticketID).Scan(&groupID)
	if errors.Is(err, sql.ErrNoRows) {
		return Group{}, fmt.Errorf("ticket %s %w", TicketKey(ticketID), ErrTicketNotFound)
	}
	if err != nil || !groupID.Valid {
		return Group{}, err
	}
	return s.GetGroup(ctx, groupID.Int64)
}

func (s *Store) GroupTickets(ctx context.Context, groupID int64) ([]Ticket, error) {
	tickets, err := s.ListTickets(ctx, TicketFilter{groupIDs: []int64{groupID}, All: true, Snooze: SnoozeAll})
	if err != nil {
		return nil, err
	}
	if len(tickets) == 0 {
		return nil, nil
	}
	if err := s.hydrateGroupTicketActivity(ctx, tickets); err != nil {
		return nil, err
	}
	slices.Reverse(tickets)
	return tickets, nil
}

func (s *Store) GroupTree(ctx context.Context, id int64, includeCancelled bool) (GroupNode, error) {
	nodes, err := s.groupForestAt(ctx, GroupFilter{IncludeCancelled: includeCancelled, Snooze: SnoozeAll}, id, time.Now())
	if err != nil {
		return GroupNode{}, err
	}
	if len(nodes) == 0 {
		return GroupNode{}, fmt.Errorf("group %s %w", GroupKey(id), ErrGroupNotFound)
	}
	return nodes[0], nil
}

func groupNodeComplete(node GroupNode) bool {
	for _, ticket := range node.Tickets {
		if !ticket.Terminal() {
			return false
		}
	}
	for _, child := range node.Groups {
		if !child.Complete {
			return false
		}
	}
	return true
}

func (s *Store) GroupRoots(ctx context.Context, filter GroupFilter) ([]GroupNode, error) {
	return s.groupForestAt(ctx, filter, 0, time.Now())
}

func (s *Store) groupForestAt(ctx context.Context, filter GroupFilter, rootID int64, at time.Time) ([]GroupNode, error) {
	if err := ValidateSnoozeFilter(filter.Snooze); err != nil {
		return nil, err
	}
	includeCancelled := filter.IncludeCancelled
	groups, err := s.listGroupsAt(ctx, at)
	if err != nil {
		return nil, err
	}
	children := make(map[int64][]Group)
	for _, group := range groups {
		children[group.ParentID] = append(children[group.ParentID], group)
	}
	var ids []int64
	var collect func(int64)
	collect = func(parent int64) {
		for _, group := range children[parent] {
			ids = append(ids, group.ID)
			collect(group.ID)
		}
	}
	selectedRoots := children[0]
	if rootID > 0 {
		selectedRoots = nil
		for _, group := range groups {
			if group.ID == rootID {
				selectedRoots = []Group{group}
				ids = append(ids, rootID)
				break
			}
		}
		if len(selectedRoots) == 0 {
			return nil, fmt.Errorf("group %s %w", GroupKey(rootID), ErrGroupNotFound)
		}
		collect(rootID)
	} else {
		collect(0)
	}
	if len(ids) == 0 {
		return nil, nil
	}
	tickets, err := s.listTicketsAt(ctx, TicketFilter{All: true, groupIDs: ids, Snooze: SnoozeAll}, at)
	if err != nil {
		return nil, err
	}
	if err := s.hydrateGroupTicketActivity(ctx, tickets); err != nil {
		return nil, err
	}
	slices.Reverse(tickets)
	byGroup := make(map[string][]Ticket)
	for _, ticket := range tickets {
		// perf: a tree enumerates its members, and bodies were 72% of a
		// whole-forest listing.
		ticket.Body = ""
		byGroup[ticket.Group] = append(byGroup[ticket.Group], ticket)
	}
	var tree func(Group) GroupNode
	tree = func(group Group) GroupNode {
		node := GroupNode{Group: group, Tickets: byGroup[group.Key]}
		for _, child := range children[group.ID] {
			node.Groups = append(node.Groups, tree(child))
		}
		node.Complete = groupNodeComplete(node)
		return node
	}
	var roots []GroupNode
	for _, group := range selectedRoots {
		if rootID == 0 && !includeCancelled && group.Status == GroupCancelled {
			continue
		}
		node := tree(group)
		if !includeCancelled {
			node = hideCancelledChildren(node)
		}
		if visible, keep := filterSnoozedGroups(node, filter.Snooze); keep {
			roots = append(roots, visible)
		}
	}
	return roots, nil
}

func hideCancelledChildren(node GroupNode) GroupNode {
	visible := make([]GroupNode, 0, len(node.Groups))
	for _, child := range node.Groups {
		if child.Status != GroupCancelled {
			visible = append(visible, hideCancelledChildren(child))
		}
	}
	node.Groups = visible
	return node
}

func filterSnoozedGroups(node GroupNode, filter SnoozeFilter) (GroupNode, bool) {
	if filter == SnoozeAll {
		return node, true
	}
	hidden := node.EffectiveSnoozedUntil != nil
	if filter != SnoozeOnly && hidden {
		return node, false
	}
	var children []GroupNode
	if node.Groups != nil {
		children = make([]GroupNode, 0, len(node.Groups))
	}
	for _, child := range node.Groups {
		if visible, keep := filterSnoozedGroups(child, filter); keep {
			children = append(children, visible)
		}
	}
	node.Groups = children
	return node, filter != SnoozeOnly || hidden || len(children) > 0
}

func (s *Store) hydrateGroupTicketActivity(ctx context.Context, tickets []Ticket) error {
	if len(tickets) == 0 {
		return nil
	}
	byID := make(map[int64]int, len(tickets))
	for i := range tickets {
		byID[tickets[i].ID] = i
		at := tickets[i].UpdatedAt
		tickets[i].LastActivityAt = &at
	}
	for start := 0; start < len(tickets); start += 500 {
		batch := tickets[start:min(start+500, len(tickets))]
		args := make([]any, 0, len(batch)*2)
		for range 2 {
			for _, ticket := range batch {
				args = append(args, ticket.ID)
			}
		}
		marks := placeholders(len(batch))
		rows, err := s.db.QueryContext(ctx, `SELECT ticket_id,MAX(created_at) FROM ticket_comments WHERE ticket_id IN (`+marks+`) GROUP BY ticket_id
   UNION ALL SELECT ticket_id,MAX(created_at) FROM ticket_events WHERE ticket_id IN (`+marks+`) GROUP BY ticket_id`, args...)
		if err != nil {
			return err
		}
		for rows.Next() {
			var id int64
			var stamp string
			if err := rows.Scan(&id, &stamp); err != nil {
				_ = rows.Close()
				return err
			}
			index := byID[id]
			at := parseTime(stamp)
			if at.After(*tickets[index].LastActivityAt) {
				tickets[index].LastActivityAt = &at
			}
		}
		if err := rows.Err(); err != nil {
			_ = rows.Close()
			return err
		}
		if err := rows.Close(); err != nil {
			return err
		}
	}
	return nil
}
