package work

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const ChoreContractVersion = 1

const (
	ChoreScheduleInterval = "interval"
	ChoreScheduleEvent    = "event"

	ChoreResultFindings = "findings"
	ChoreResultReport   = "report"
	ChoreResultTicket   = "ticket"
	ChoreResultNone     = "none"
)

// ChoreContract is the executor-neutral agreement copied into every run. It
// never starts an executor or grants remediation authority implicitly.
type ChoreContract struct {
	Version     int                    `json:"version"`
	Schedule    ChoreSchedule          `json:"schedule"`
	Scope       ChoreScope             `json:"scope"`
	Executor    ChoreExecutorPolicy    `json:"executor"`
	Output      ChoreOutputContract    `json:"output"`
	Dedup       ChoreDedupPolicy       `json:"dedup"`
	Promotion   ChorePromotionPolicy   `json:"promotion"`
	Retry       ChoreRetryPolicy       `json:"retry"`
	Escalation  ChoreEscalationPolicy  `json:"escalation"`
	Remediation ChoreRemediationPolicy `json:"remediation"`
}

type ChoreSchedule struct {
	Kind       string `json:"kind"`
	Expression string `json:"expression"`
}

type ChoreScope struct {
	Repositories []string `json:"repositories"`
	ContextRefs  []string `json:"context_refs"`
}

type ChoreExecutorPolicy struct {
	Eligible  []string `json:"eligible"`
	Preferred string   `json:"preferred"`
}

type ChoreOutputContract struct {
	Schema           string   `json:"schema"`
	Version          int      `json:"version"`
	RequiredEvidence []string `json:"required_evidence"`
	Destination      string   `json:"destination"`
}

type ChoreDedupPolicy struct {
	Strategy string `json:"strategy"`
	Scope    string `json:"scope"`
}

type ChorePromotionPolicy struct {
	Mode      string `json:"mode"`
	Threshold int    `json:"threshold"`
}

type ChoreRetryPolicy struct {
	MaxAttempts  int    `json:"max_attempts"`
	Backoff      string `json:"backoff"`
	ClaimTimeout string `json:"claim_timeout"`
}

type ChoreEscalationPolicy struct {
	AfterAttempts int    `json:"after_attempts"`
	Audience      string `json:"audience"`
}

type ChoreRemediationPolicy struct {
	Allowed bool `json:"allowed"`
}

func defaultChoreContract(r Chore) ChoreContract {
	eligible := []string{}
	if executor := strings.TrimSpace(r.Executor); executor != "" {
		eligible = append(eligible, executor)
	}
	return ChoreContract{
		Version:  ChoreContractVersion,
		Schedule: ChoreSchedule{Kind: ChoreScheduleInterval, Expression: strings.TrimSpace(strings.ToLower(r.Cadence))},
		Scope: ChoreScope{
			Repositories: []string{},
			ContextRefs:  []string{},
		},
		Executor: ChoreExecutorPolicy{Eligible: eligible, Preferred: strings.TrimSpace(r.Executor)},
		Output: ChoreOutputContract{
			Schema: "bitwing.findings", Version: 1, RequiredEvidence: []string{}, Destination: ChoreResultFindings,
		},
		Dedup:       ChoreDedupPolicy{Strategy: "fingerprint", Scope: "source"},
		Promotion:   ChorePromotionPolicy{Mode: "manual", Threshold: 0},
		Retry:       ChoreRetryPolicy{MaxAttempts: 1, ClaimTimeout: "30m"},
		Escalation:  ChoreEscalationPolicy{AfterAttempts: 1, Audience: "owner"},
		Remediation: ChoreRemediationPolicy{Allowed: false},
	}
}

func normalizeStrings(values []string, field string) ([]string, error) {
	out := make([]string, 0, len(values))
	seen := make(map[string]bool, len(values))
	for i, raw := range values {
		value := strings.TrimSpace(raw)
		if value == "" {
			return nil, fmt.Errorf("%s %d is empty", field, i)
		}
		if !seen[value] {
			seen[value] = true
			out = append(out, value)
		}
	}
	return out, nil
}

func prepareChoreContract(r Chore) (ChoreContract, error) {
	c := r.Contract
	if c.Version == 0 {
		c = defaultChoreContract(r)
	}
	if c.Version != ChoreContractVersion {
		return ChoreContract{}, fmt.Errorf("chore contract version %d is unsupported; want %d", c.Version, ChoreContractVersion)
	}
	c.Schedule.Kind = strings.TrimSpace(strings.ToLower(c.Schedule.Kind))
	c.Schedule.Expression = strings.TrimSpace(c.Schedule.Expression)
	if c.Schedule.Kind == "" {
		c.Schedule.Kind = ChoreScheduleInterval
	}
	if c.Schedule.Expression == "" && c.Schedule.Kind == ChoreScheduleInterval {
		c.Schedule.Expression = strings.TrimSpace(strings.ToLower(r.Cadence))
	}
	switch c.Schedule.Kind {
	case ChoreScheduleInterval:
		c.Schedule.Expression = strings.ToLower(c.Schedule.Expression)
		if _, err := parseCadence(c.Schedule.Expression); err != nil {
			return ChoreContract{}, err
		}
	case ChoreScheduleEvent:
		if c.Schedule.Expression == "" {
			return ChoreContract{}, fmt.Errorf("event schedule expression is required")
		}
	default:
		return ChoreContract{}, fmt.Errorf("chore schedule kind %q is invalid; want interval or event", c.Schedule.Kind)
	}

	var err error
	if c.Scope.Repositories, err = normalizeStrings(c.Scope.Repositories, "repository scope"); err != nil {
		return ChoreContract{}, err
	}
	if c.Scope.ContextRefs, err = normalizeStrings(c.Scope.ContextRefs, "context reference"); err != nil {
		return ChoreContract{}, err
	}
	if c.Executor.Eligible, err = normalizeStrings(c.Executor.Eligible, "eligible executor"); err != nil {
		return ChoreContract{}, err
	}
	c.Executor.Preferred = strings.TrimSpace(c.Executor.Preferred)
	if c.Executor.Preferred == "" {
		c.Executor.Preferred = strings.TrimSpace(r.Executor)
	}
	if c.Executor.Preferred == "" && len(c.Executor.Eligible) > 0 {
		c.Executor.Preferred = c.Executor.Eligible[0]
	}
	if c.Executor.Preferred == "" {
		return ChoreContract{}, fmt.Errorf("preferred executor is required")
	}
	if len(c.Executor.Eligible) == 0 {
		c.Executor.Eligible = []string{c.Executor.Preferred}
	}
	if !slices.Contains(c.Executor.Eligible, c.Executor.Preferred) {
		return ChoreContract{}, fmt.Errorf("preferred executor %q is not eligible", c.Executor.Preferred)
	}

	c.Output.Schema = strings.TrimSpace(c.Output.Schema)
	if c.Output.Schema == "" {
		c.Output.Schema = "bitwing.findings"
	}
	if c.Output.Version == 0 {
		c.Output.Version = 1
	}
	if c.Output.Version < 1 {
		return ChoreContract{}, fmt.Errorf("output schema version must be positive")
	}
	if c.Output.RequiredEvidence, err = normalizeStrings(c.Output.RequiredEvidence, "required evidence kind"); err != nil {
		return ChoreContract{}, err
	}
	c.Output.Destination = strings.TrimSpace(strings.ToLower(c.Output.Destination))
	if c.Output.Destination == "" {
		c.Output.Destination = ChoreResultFindings
	}
	if !slices.Contains([]string{ChoreResultFindings, ChoreResultReport, ChoreResultTicket, ChoreResultNone}, c.Output.Destination) {
		return ChoreContract{}, fmt.Errorf("result destination %q is invalid", c.Output.Destination)
	}

	c.Dedup.Strategy = strings.TrimSpace(strings.ToLower(c.Dedup.Strategy))
	if c.Dedup.Strategy == "" {
		c.Dedup.Strategy = "fingerprint"
	}
	if !slices.Contains([]string{"fingerprint", "none"}, c.Dedup.Strategy) {
		return ChoreContract{}, fmt.Errorf("dedup strategy %q is invalid", c.Dedup.Strategy)
	}
	c.Dedup.Scope = strings.TrimSpace(c.Dedup.Scope)
	if c.Dedup.Scope == "" {
		c.Dedup.Scope = "source"
	}

	c.Promotion.Mode = strings.TrimSpace(strings.ToLower(c.Promotion.Mode))
	if c.Promotion.Mode == "" {
		c.Promotion.Mode = "manual"
	}
	if !slices.Contains([]string{"manual", "threshold", "never"}, c.Promotion.Mode) {
		return ChoreContract{}, fmt.Errorf("promotion mode %q is invalid", c.Promotion.Mode)
	}
	if c.Promotion.Mode == "threshold" && c.Promotion.Threshold < 1 {
		return ChoreContract{}, fmt.Errorf("threshold promotion requires a positive threshold")
	}
	if c.Promotion.Mode != "threshold" {
		c.Promotion.Threshold = 0
	}

	if c.Retry.MaxAttempts == 0 {
		c.Retry.MaxAttempts = 1
	}
	if c.Retry.MaxAttempts < 1 {
		return ChoreContract{}, fmt.Errorf("retry max attempts must be positive")
	}
	c.Retry.Backoff = strings.TrimSpace(strings.ToLower(c.Retry.Backoff))
	if c.Retry.Backoff != "" {
		if _, err := parseCadence(c.Retry.Backoff); err != nil {
			return ChoreContract{}, fmt.Errorf("retry backoff: %w", err)
		}
	}
	c.Retry.ClaimTimeout = strings.TrimSpace(strings.ToLower(c.Retry.ClaimTimeout))
	if c.Retry.ClaimTimeout == "" {
		c.Retry.ClaimTimeout = "30m"
	}
	if _, err := parseCadence(c.Retry.ClaimTimeout); err != nil {
		return ChoreContract{}, fmt.Errorf("claim timeout: %w", err)
	}
	if c.Escalation.AfterAttempts == 0 {
		c.Escalation.AfterAttempts = c.Retry.MaxAttempts
	}
	if c.Escalation.AfterAttempts < 1 {
		return ChoreContract{}, fmt.Errorf("escalation after attempts must be positive")
	}
	c.Escalation.Audience = strings.TrimSpace(c.Escalation.Audience)
	if c.Escalation.Audience == "" {
		c.Escalation.Audience = "owner"
	}
	return c, nil
}

func encodeChoreContract(c ChoreContract) (string, error) {
	b, err := json.Marshal(c)
	if err != nil {
		return "", fmt.Errorf("encode chore contract: %w", err)
	}
	return string(b), nil
}

func decodeChoreContract(raw string) (ChoreContract, error) {
	if strings.TrimSpace(raw) == "" || strings.TrimSpace(raw) == "{}" {
		return ChoreContract{}, fmt.Errorf("chore contract is missing")
	}
	var contract ChoreContract
	if err := json.Unmarshal([]byte(raw), &contract); err != nil {
		return ChoreContract{}, fmt.Errorf("decode chore contract: %w", err)
	}
	return prepareChoreContract(Chore{Contract: contract})
}
