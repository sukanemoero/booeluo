// Package budget enforces the budget for live provider calls: the Ledger
// contract, the Gate every attempt goes through (reserve -> record ->
// dispatch -> settle) and the account policy (AccountSpec). The normal
// deployment uses the native PostgreSQL ledger (postgres.BudgetLedger).
//
// This file also holds the legacy client (CLI) of the first campaigns,
// kept as an explicit opt-in for the unversioned provider file: its
// authority is the external, append-only campaign ledger at
// /tmp/claude/booeluo-budget (ledger.py: JSONL events under an exclusive
// flock, Decimal money, policy.json limits). This package never keeps its
// own allowance: every attempt reserves through the ledger before dispatch
// and settles after, so restarts, new processes, new agents or a reset
// database cannot create a fresh allowance.
//
// The client calls the ledger CLI with `python3 -I` (isolated mode, no
// user site or environment influence) and a minimal environment, so there
// is exactly one implementation of the lock and file format. Arguments
// never carry secrets, prompts or image data (validated here).
//
// Global paid concurrency is enforced by the ledger across processes (it
// refuses a second open paid reservation); Gate additionally serializes
// paid calls inside one process so a process never races itself into a
// refusal.
package budget

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
	"time"
)

// Defaults of the campaign ledger.
const (
	DefaultLedgerScript = "/tmp/claude/booeluo-budget/ledger.py"
	DefaultPython       = "python3"
	DefaultTimeout      = 30 * time.Second
	// FreeModelSuffix mirrors policy.json free_model_suffix.
	FreeModelSuffix = ":free"
	maxOutput       = 64 << 10
)

// Phase is the ledger phase (money limit) of a reservation.
type Phase string

// Phases.
const (
	PhaseSmoke    Phase = "smoke"
	PhaseCampaign Phase = "campaign"
)

// SettleStatus is the ledger settlement status.
type SettleStatus string

// Settlement statuses.
const (
	SettleOK      SettleStatus = "ok"
	SettleFailed  SettleStatus = "failed"
	SettleUnknown SettleStatus = "unknown"
)

// ReserveRequest is one attempt admission.
type ReserveRequest struct {
	Capability    string
	Model         string
	LogicalID     string
	EstUSD        string
	Phase         Phase
	Upstream      string
	Purpose       string
	FixtureRef    string
	PriceSnapshot string
	Bounds        string
	// Free marks an attempt that holds no money: a free model, or a
	// connection billed as free (self-hosted). The native ledger records
	// it with a zero reservation outside the paid concurrency limit; the
	// legacy CLI decides by the model suffix alone.
	Free bool
}

// Reservation is an admitted attempt.
type Reservation struct {
	ID          string `json:"reservation_id"`
	Attempt     int    `json:"attempt"`
	ReservedUSD string `json:"reserved_usd"`
}

// SettleRequest settles a reservation.
type SettleRequest struct {
	ReservationID     string
	ActualUSD         string
	Status            SettleStatus
	ProviderRequestID string
	// UsageJSON is a compact JSON object of numeric usage fields only.
	UsageJSON string
	Note      string
}

// Status is the ledger status summary.
type Status struct {
	OK                   bool     `json:"ok"`
	TestLedger           bool     `json:"test_ledger"`
	SettledUSD           string   `json:"settled_usd"`
	UnresolvedUSD        string   `json:"unresolved_usd"`
	InFlightReservedUSD  string   `json:"in_flight_reserved_usd"`
	CommittedUSD         string   `json:"committed_usd"`
	RemainingSmokeUSD    string   `json:"remaining_smoke_usd"`
	RemainingTotalUSD    string   `json:"remaining_total_usd"`
	Attempts             int      `json:"attempts"`
	MaxAttempts          int      `json:"max_attempts"`
	RemainingAttempts    int      `json:"remaining_attempts"`
	OpenPaidReservations []string `json:"open_paid_reservations"`
	UnknownReservations  []string `json:"unknown_reservations"`
	// Account, CapUSD and MaxConcurrentPaid are reported by the native
	// ledger only.
	Account           string `json:"account,omitempty"`
	CapUSD            string `json:"cap_usd,omitempty"`
	MaxConcurrentPaid int    `json:"max_concurrent_paid,omitempty"`
}

// RefusedError is a policy refusal (ledger exit code 2).
type RefusedError struct {
	Reason string
	// Concurrency is true when the refusal is the paid concurrency limit
	// (a later attempt may be admitted); every other refusal is a limit
	// that needs owner action.
	Concurrency bool
}

func (e *RefusedError) Error() string { return "budget ledger refused: " + e.Reason }

// ErrLedger is an integrity or usage error of the ledger (exit code 3) or
// a failure to run it. Live calls must not proceed.
var ErrLedger = errors.New("budget ledger unavailable or inconsistent")

// Ledger is the budget authority every provider attempt reserves through:
// the native PostgreSQL ledger (postgres.BudgetLedger, the normal
// deployment) or the legacy campaign ledger CLI (CLI, explicit opt-in).
type Ledger interface {
	Reserve(ctx context.Context, r ReserveRequest) (Reservation, error)
	Settle(ctx context.Context, s SettleRequest) error
	Status(ctx context.Context) (Status, error)
}

// CLI runs ledger.py.
type CLI struct {
	Python string
	Script string
	// Dir is passed as --ledger-dir (tests only; empty for the real
	// campaign ledger).
	Dir     string
	Timeout time.Duration
}

// NewCLI returns the client of the real campaign ledger.
func NewCLI() *CLI {
	return &CLI{Python: DefaultPython, Script: DefaultLedgerScript, Timeout: DefaultTimeout}
}

var (
	argRe   = regexp.MustCompile(`^[\x20-\x7e]{0,256}$`)
	moneyRe = regexp.MustCompile(`^[0-9]{1,6}(\.[0-9]{1,12})?$`)
	resIDRe = regexp.MustCompile(`^res-[0-9a-f]{16}$`)
	idRe    = regexp.MustCompile(`^[\x21-\x7e]{1,128}$`)
)

// safeArg rejects anything that could smuggle content: non-printable,
// long values and data URLs.
func safeArg(name, v string) error {
	if !argRe.MatchString(v) || strings.Contains(strings.ToLower(v), "data:") || strings.Contains(strings.ToLower(v), "base64") {
		return fmt.Errorf("budget: %s is not a safe ledger field", name)
	}
	return nil
}

// CheckReserve validates a reservation request the way every ledger
// implementation must: printable identifiers, a plain decimal estimate and
// no field that could carry content (prompts, images, keys).
func CheckReserve(r ReserveRequest) error {
	_, err := r.args()
	return err
}

// CheckSettle validates a settlement request (see CheckReserve).
func CheckSettle(s SettleRequest) error {
	_, err := s.args()
	return err
}

func (r ReserveRequest) args() ([]string, error) {
	if r.Phase == "" {
		r.Phase = PhaseSmoke
	}
	if r.Phase != PhaseSmoke && r.Phase != PhaseCampaign {
		return nil, errors.New("budget: unknown phase")
	}
	if !idRe.MatchString(r.Capability) || !idRe.MatchString(r.Model) || !idRe.MatchString(r.LogicalID) {
		return nil, errors.New("budget: capability, model and logical id are required printable identifiers")
	}
	if !moneyRe.MatchString(r.EstUSD) {
		return nil, errors.New("budget: estimate must be a plain decimal")
	}
	a := []string{"reserve", "--capability", r.Capability, "--model", r.Model, "--est-usd", r.EstUSD,
		"--logical-id", r.LogicalID, "--phase", string(r.Phase)}
	for _, o := range []struct{ flag, v string }{{"--upstream", r.Upstream}, {"--purpose", r.Purpose},
		{"--fixture-ref", r.FixtureRef}, {"--price-snapshot", r.PriceSnapshot}, {"--bounds", r.Bounds}} {
		if o.v == "" {
			continue
		}
		if err := safeArg(o.flag, o.v); err != nil {
			return nil, err
		}
		a = append(a, o.flag, o.v)
	}
	return a, nil
}

func (s SettleRequest) args() ([]string, error) {
	if !resIDRe.MatchString(s.ReservationID) {
		return nil, errors.New("budget: reservation id is invalid")
	}
	if !moneyRe.MatchString(s.ActualUSD) {
		return nil, errors.New("budget: actual amount must be a plain decimal")
	}
	switch s.Status {
	case SettleOK, SettleFailed, SettleUnknown:
	default:
		return nil, errors.New("budget: unknown settlement status")
	}
	a := []string{"settle", "--reservation-id", s.ReservationID, "--actual-usd", s.ActualUSD, "--status", string(s.Status)}
	if s.ProviderRequestID != "" {
		if !idRe.MatchString(s.ProviderRequestID) {
			return nil, errors.New("budget: provider request id is invalid")
		}
		a = append(a, "--provider-request-id", s.ProviderRequestID)
	}
	if s.UsageJSON != "" {
		if len(s.UsageJSON) > 2048 {
			return nil, errors.New("budget: usage json too large")
		}
		var m map[string]any
		if err := json.Unmarshal([]byte(s.UsageJSON), &m); err != nil {
			return nil, errors.New("budget: usage json must be an object")
		}
		for k, v := range m {
			switch v.(type) {
			case float64, bool, string:
			default:
				return nil, fmt.Errorf("budget: usage field %q must be scalar", k)
			}
			if sv, ok := v.(string); ok {
				if err := safeArg("usage "+k, sv); err != nil {
					return nil, err
				}
			}
		}
		a = append(a, "--usage-json", s.UsageJSON)
	}
	if s.Note != "" {
		if err := safeArg("note", s.Note); err != nil {
			return nil, err
		}
		a = append(a, "--note", s.Note)
	}
	return a, nil
}

// run executes the CLI and decodes its JSON output.
func (c *CLI) run(ctx context.Context, args []string, out any) error {
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = DefaultTimeout
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	full := []string{"-I", c.Script}
	if c.Dir != "" {
		full = append(full, "--ledger-dir", c.Dir)
	}
	full = append(full, args...)
	cmd := exec.CommandContext(ctx, c.Python, full...)
	// Minimal environment: python -I ignores PYTHON* variables anyway.
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin", "LC_ALL=C.UTF-8"}
	var stdout, stderr limitedBuffer
	stdout.max, stderr.max = maxOutput, 4096
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	var exitErr *exec.ExitError
	code := 0
	if errors.As(err, &exitErr) {
		code = exitErr.ExitCode()
	} else if err != nil {
		return fmt.Errorf("%w: %v", ErrLedger, err)
	}
	var env struct {
		OK    bool   `json:"ok"`
		Error string `json:"error"`
	}
	raw := stdout.Bytes()
	if jerr := json.Unmarshal(raw, &env); jerr != nil {
		return fmt.Errorf("%w: unreadable ledger output (exit %d)", ErrLedger, code)
	}
	switch {
	case code == 0 && env.OK:
		if out != nil {
			if err := json.Unmarshal(raw, out); err != nil {
				return fmt.Errorf("%w: unreadable ledger output", ErrLedger)
			}
		}
		return nil
	case code == 2:
		return &RefusedError{Reason: env.Error, Concurrency: strings.Contains(env.Error, "concurrency")}
	}
	return fmt.Errorf("%w: %s (exit %d)", ErrLedger, env.Error, code)
}

// Reserve implements Ledger.
func (c *CLI) Reserve(ctx context.Context, r ReserveRequest) (Reservation, error) {
	a, err := r.args()
	if err != nil {
		return Reservation{}, err
	}
	var res Reservation
	if err := c.run(ctx, a, &res); err != nil {
		return Reservation{}, err
	}
	if !resIDRe.MatchString(res.ID) || !moneyRe.MatchString(res.ReservedUSD) || res.Attempt < 1 {
		return Reservation{}, fmt.Errorf("%w: invalid reservation output", ErrLedger)
	}
	return res, nil
}

// Settle implements Ledger.
func (c *CLI) Settle(ctx context.Context, s SettleRequest) error {
	a, err := s.args()
	if err != nil {
		return err
	}
	return c.run(ctx, a, nil)
}

// Status implements Ledger.
func (c *CLI) Status(ctx context.Context) (Status, error) {
	var st Status
	err := c.run(ctx, []string{"status"}, &st)
	return st, err
}

type limitedBuffer struct {
	bytes.Buffer
	max int
}

func (b *limitedBuffer) Write(p []byte) (int, error) {
	if room := b.max - b.Len(); room > 0 {
		if len(p) > room {
			b.Buffer.Write(p[:room])
		} else {
			b.Buffer.Write(p)
		}
	}
	return len(p), nil
}

// IsFree reports whether model is a free model per the ledger policy.
func IsFree(model string) bool { return strings.HasSuffix(model, FreeModelSuffix) }
