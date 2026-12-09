package work

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"sort"
	"time"
)

// MaxExtBytes stops the store being used as a document database.
const MaxExtBytes = 64 * 1024

var extNamespacePattern = regexp.MustCompile(`^[a-z][a-z0-9_-]{0,63}$`)

var ErrExtNotFound = errors.New("no extension data for that namespace")

// ExtField is one namespace's payload on one ticket, stored verbatim. bitwing
// carries extension data but never acts on it: no turn derivation, gate, or
// state transition may read a namespace's contents. Validation is therefore
// thin -- JSON object, safe namespace name, size cap -- and says nothing about
// the contents.
type ExtField struct {
	Namespace string          `json:"namespace"`
	Data      json.RawMessage `json:"data"`
	UpdatedAt time.Time       `json:"updated_at"`
}

func ValidateExtNamespace(ns string) error {
	if ns == "" {
		return fmt.Errorf("--ns is required\n  example: --ns runner")
	}
	if !extNamespacePattern.MatchString(ns) {
		return fmt.Errorf("namespace %q is not usable: use lowercase letters, digits, - and _, starting with a letter (max 64)", ns)
	}
	return nil
}

func validateExtPayload(data []byte) (json.RawMessage, error) {
	if len(data) == 0 {
		return nil, fmt.Errorf("--data is required and must be a JSON object\n  example: --data '{\"run_url\":\"http://localhost:4780/runs/91\"}'")
	}
	if len(data) > MaxExtBytes {
		return nil, fmt.Errorf("extension payload is %d bytes, over the %d byte cap", len(data), MaxExtBytes)
	}
	var probe map[string]any
	if err := json.Unmarshal(data, &probe); err != nil {
		return nil, fmt.Errorf("extension payload must be a well-formed JSON object: %w", err)
	}
	if probe == nil {
		return nil, fmt.Errorf("extension payload must be a JSON object, not null")
	}
	return json.RawMessage(data), nil
}

// SetExt replaces a namespace's payload: namespaces do not merge, a set is the whole value.
func (s *Store) SetExt(ctx context.Context, ticketID int64, ns string, data []byte) (ExtField, error) {
	if err := ValidateExtNamespace(ns); err != nil {
		return ExtField{}, err
	}
	raw, err := validateExtPayload(data)
	if err != nil {
		return ExtField{}, err
	}
	ts := now()
	if _, err := s.db.ExecContext(ctx,
		`INSERT INTO ticket_ext (ticket_id, namespace, data, updated_at)
		 VALUES (?, ?, ?, ?)
		 ON CONFLICT(ticket_id, namespace) DO UPDATE SET data = excluded.data, updated_at = excluded.updated_at`,
		ticketID, ns, string(raw), ts); err != nil {
		return ExtField{}, fmt.Errorf("set extension %q on %s: %w", ns, TicketKey(ticketID), err)
	}
	at, _ := time.Parse(time.RFC3339, ts)
	return ExtField{Namespace: ns, Data: raw, UpdatedAt: at}, nil
}

// GetExt returns ErrExtNotFound for a namespace never set, not an empty value.
func (s *Store) GetExt(ctx context.Context, ticketID int64, ns string) (ExtField, error) {
	if err := ValidateExtNamespace(ns); err != nil {
		return ExtField{}, err
	}
	var data, updated string
	err := s.db.QueryRowContext(ctx,
		`SELECT data, updated_at FROM ticket_ext WHERE ticket_id = ? AND namespace = ?`,
		ticketID, ns).Scan(&data, &updated)
	if errors.Is(err, sql.ErrNoRows) {
		return ExtField{}, fmt.Errorf("%s has no %q extension data: %w", TicketKey(ticketID), ns, ErrExtNotFound)
	}
	if err != nil {
		return ExtField{}, fmt.Errorf("get extension %q on %s: %w", ns, TicketKey(ticketID), err)
	}
	at, _ := time.Parse(time.RFC3339, updated)
	return ExtField{Namespace: ns, Data: json.RawMessage(data), UpdatedAt: at}, nil
}

func (s *Store) ListExt(ctx context.Context, ticketID int64) ([]ExtField, error) {
	rows, err := s.db.QueryContext(ctx,
		`SELECT namespace, data, updated_at FROM ticket_ext WHERE ticket_id = ? ORDER BY namespace`, ticketID)
	if err != nil {
		return nil, fmt.Errorf("list extensions on %s: %w", TicketKey(ticketID), err)
	}
	defer func() { _ = rows.Close() }()
	var out []ExtField
	for rows.Next() {
		var ns, data, updated string
		if err := rows.Scan(&ns, &data, &updated); err != nil {
			return nil, err
		}
		at, _ := time.Parse(time.RFC3339, updated)
		out = append(out, ExtField{Namespace: ns, Data: json.RawMessage(data), UpdatedAt: at})
	}
	return out, rows.Err()
}

// ExtMap is the inline shape on `ticket show -o json`: namespace to payload.
func (s *Store) ExtMap(ctx context.Context, ticketID int64) (map[string]json.RawMessage, error) {
	fields, err := s.ListExt(ctx, ticketID)
	if err != nil || len(fields) == 0 {
		return nil, err
	}
	out := make(map[string]json.RawMessage, len(fields))
	for _, f := range fields {
		out[f.Namespace] = f.Data
	}
	return out, nil
}

func (s *Store) ClearExt(ctx context.Context, ticketID int64, ns string) (bool, error) {
	if err := ValidateExtNamespace(ns); err != nil {
		return false, err
	}
	res, err := s.db.ExecContext(ctx,
		`DELETE FROM ticket_ext WHERE ticket_id = ? AND namespace = ?`, ticketID, ns)
	if err != nil {
		return false, fmt.Errorf("clear extension %q on %s: %w", ns, TicketKey(ticketID), err)
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// ExtLink: a payload carrying both url and label renders as a link. Convention, not schema.
type ExtLink struct {
	Namespace string `json:"namespace"`
	URL       string `json:"url"`
	Label     string `json:"label"`
}

func ExtLinks(fields []ExtField) []ExtLink {
	var out []ExtLink
	for _, f := range fields {
		var m struct {
			URL   string `json:"url"`
			Label string `json:"label"`
		}
		if err := json.Unmarshal(f.Data, &m); err != nil {
			continue
		}
		if !safeExtLinkURL(m.URL) || m.Label == "" {
			continue
		}
		out = append(out, ExtLink{Namespace: f.Namespace, URL: m.URL, Label: m.Label})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Namespace < out[j].Namespace })
	return out
}

func safeExtLinkURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	return (u.Scheme == "http" || u.Scheme == "https") && u.Host != ""
}
