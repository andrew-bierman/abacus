package core

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os/exec"
	"strings"
	"time"
	"unicode"
)

// The factory/supervisor contract, factory.v1: one out-of-process program per supervisor
// (lambe, gc, omnigent, or any third party) behind the same verbs. See docs/factory-contract.md.
// Reuses abacus shapes: schema_version 1, the error envelope, doctor checks, and abacus.action.v1
// for writes. Additive only within api_version 1: new optional keys, new verbs, new capability
// flags and new open-set string values; unknown keys and values are ignored.

// FactoryAPIVersion is the only api_version this client reads.
const FactoryAPIVersion = 1

// FactoryVersion is the answer to `version --json`.
type FactoryVersion struct {
	Version      string              `json:"version"`
	APIVersion   int                 `json:"api_version"`
	Capabilities FactoryCapabilities `json:"capabilities,omitempty"`
	// SchemaVersion is 1 when the adapter sends it; lambe's version does not.
	SchemaVersion int `json:"schema_version,omitempty"`
}

// FactoryCapabilities says which verbs an adapter offers. Omitted means false, except
// ReadOnly which defaults to true. A missing verb is hidden by the caller, never an error.
type FactoryCapabilities struct {
	Lanes       bool  `json:"lanes,omitempty"`
	Attention   bool  `json:"attention,omitempty"`
	Runs        bool  `json:"runs,omitempty"`
	Queue       bool  `json:"queue,omitempty"`
	History     bool  `json:"history,omitempty"`
	Actions     bool  `json:"actions,omitempty"`
	Preview     bool  `json:"preview,omitempty"`
	Idempotency bool  `json:"idempotency,omitempty"`
	ExpectState bool  `json:"expect_state,omitempty"`
	Reason      bool  `json:"reason,omitempty"`
	Workflow    bool  `json:"workflow,omitempty"`
	Remote      bool  `json:"remote,omitempty"`
	Quota       bool  `json:"quota,omitempty"`
	Spend       bool  `json:"spend,omitempty"`
	ReadOnly    *bool `json:"read_only,omitempty"`
}

// Has reports whether cap is offered. Before version is known, reads are assumed present and
// writes absent, so a partial adapter degrades instead of erroring.
func (c FactoryCapabilities) Has(cap string) bool {
	switch cap {
	case "lanes":
		return c.Lanes
	case "attention":
		return c.Attention
	case "runs":
		return c.Runs
	case "queue":
		return c.Queue
	case "history":
		return c.History
	case "actions":
		return c.Actions
	case "preview":
		return c.Preview
	case "idempotency":
		return c.Idempotency
	case "expect_state":
		return c.ExpectState
	case "reason":
		return c.Reason
	case "workflow":
		return c.Workflow
	case "remote":
		return c.Remote
	case "quota":
		return c.Quota
	case "spend":
		return c.Spend
	case "read_only":
		if c.ReadOnly != nil {
			return *c.ReadOnly
		}
		return true
	}
	return false
}

// FactoryLanesDoc is the answer to `lanes --json`: the same FactoryHostLane shape as `factory`.
type FactoryLanesDoc struct {
	SchemaVersion int               `json:"schema_version"`
	Lanes         []FactoryHostLane `json:"lanes"`
	CollectedAt   string            `json:"collected_at,omitempty"`
}

// FactoryAttentionDoc is the answer to `attention --json`.
type FactoryAttentionDoc struct {
	SchemaVersion int                    `json:"schema_version"`
	Attention     []FactoryAttentionItem `json:"attention"`
}

// FactoryRun is one supervised run, as in `runs --json`. The id is the task id
// (lambe's `issue` renamed); `issue` is accepted on input as an alias.
type FactoryRun struct {
	ID             string `json:"id"`
	Title          string `json:"title,omitempty"`
	Session        string `json:"session,omitempty"`
	Attempt        int    `json:"attempt,omitempty"`
	State          string `json:"state"`
	LastEventAge   string `json:"last_event_age,omitempty"`
	LastEventAt    string `json:"last_event_at,omitempty"`
	Phase          string `json:"phase,omitempty"`
	Workflow       string `json:"workflow,omitempty"`
	Machine        string `json:"machine,omitempty"`
	Actor          string `json:"actor,omitempty"`
	LastActivityAt string `json:"last_activity_at,omitempty"`
	Stalled        bool   `json:"stalled,omitempty"`
	URL            string `json:"url,omitempty"`
}

func (r *FactoryRun) UnmarshalJSON(data []byte) error {
	type alias FactoryRun
	var a struct {
		alias
		Issue string `json:"issue"`
	}
	if err := json.Unmarshal(data, &a); err != nil {
		return err
	}
	*r = FactoryRun(a.alias)
	if r.ID == "" {
		r.ID = a.Issue
	}
	return nil
}

// FactoryRunsDoc is the answer to `runs --json`.
type FactoryRunsDoc struct {
	SchemaVersion int          `json:"schema_version"`
	Runs          []FactoryRun `json:"runs"`
}

// FactoryQueueDoc is the answer to `queue --json`: the supervisor's queued work, with blockers.
type FactoryQueueDoc struct {
	SchemaVersion int                `json:"schema_version"`
	Queue         []FactoryQueueItem `json:"queue"`
}

// FactoryQueueItem is one queued issue.
type FactoryQueueItem struct {
	ID       string           `json:"id"`
	Title    string           `json:"title,omitempty"`
	Blocked  bool             `json:"blocked,omitempty"`
	Machine  string           `json:"machine,omitempty"`
	Blockers []FactoryBlocker `json:"blockers,omitempty"`
}

// FactoryBlocker is one issue blocking a queued issue.
type FactoryBlocker struct {
	ID    string `json:"id"`
	Title string `json:"title,omitempty"`
}

// FactoryHistoryDoc is the answer to `history --json`: finished runs.
type FactoryHistoryDoc struct {
	SchemaVersion int                  `json:"schema_version"`
	History       []FactoryHistoryItem `json:"history"`
}

// FactoryHistoryItem is one finished run.
type FactoryHistoryItem struct {
	ID        string `json:"id"`
	Title     string `json:"title,omitempty"`
	State     string `json:"state,omitempty"`
	Phase     string `json:"phase,omitempty"`
	Outcome   string `json:"outcome,omitempty"`
	Attempt   int    `json:"attempt,omitempty"`
	UpdatedAt string `json:"updated_at,omitempty"`
}

// FactoryDoctor is the answer to `doctor -json`: a bare array of checks, exit 1 iff any fail.
type FactoryDoctor []Check

// FactoryClient runs one configured adapter command. Command is the argv prefix, for example
// ["lambe"] or ["/path/to/factory-adapter.sh"]. Every verb is `<command> <verb> --json`
// (doctor uses `-json`); diagnostics go to stderr, exit 0 even for structured errors.
type FactoryClient struct {
	Command []string
	Timeout time.Duration

	version *FactoryVersion
}

// NewFactoryClient builds a client for a configured adapter command.
func NewFactoryClient(command []string) *FactoryClient {
	return &FactoryClient{Command: append([]string(nil), command...), Timeout: 10 * time.Second}
}

// Version fetches (and caches) `version --json`.
func (c *FactoryClient) Version(ctx context.Context) (FactoryVersion, error) {
	if c.version != nil {
		return *c.version, nil
	}
	var v FactoryVersion
	if err := c.runJSON(ctx, "version", &v); err != nil {
		return FactoryVersion{}, err
	}
	if v.APIVersion != FactoryAPIVersion {
		return FactoryVersion{}, fmt.Errorf("factory adapter %q: api_version %d, want %d", c.name(), v.APIVersion, FactoryAPIVersion)
	}
	c.version = &v
	return v, nil
}

// Has reports whether the adapter offers cap, fetching version first.
func (c *FactoryClient) Has(ctx context.Context, cap string) bool {
	v, err := c.Version(ctx)
	if err != nil {
		// Unknown version: reads assumed, writes not. Never an error to the caller.
		switch cap {
		case "lanes", "attention", "runs", "read_only":
			return true
		}
		return false
	}
	return v.Capabilities.Has(cap)
}

// FactoryReadError is a read verb the adapter answered with an error document:
// it is there, and could not read its supervisor.
type FactoryReadError struct {
	Verb string
	Body ErrorBody
}

func (e *FactoryReadError) Error() string {
	return cmp.Or(Sanitize(e.Body.Message), "adapter "+e.Verb+" failed")
}

// claims reports whether a verb that failed with err was one the adapter offers.
// Only a version that leaves the verb out excuses the failure.
func (c *FactoryClient) claims(ctx context.Context, verb string, err error) bool {
	var re *FactoryReadError
	if errors.As(err, &re) {
		return true
	}
	v, verr := c.Version(ctx)
	return verr != nil || v.Capabilities.Has(verb)
}

// Doctor runs `doctor -json`.
func (c *FactoryClient) Doctor(ctx context.Context) (FactoryDoctor, error) {
	var d FactoryDoctor
	if err := c.runJSON(ctx, "doctor", &d); err != nil {
		return nil, err
	}
	return d, nil
}

// Lanes runs `lanes --json`.
func (c *FactoryClient) Lanes(ctx context.Context) (FactoryLanesDoc, error) {
	var doc FactoryLanesDoc
	if err := c.runJSON(ctx, "lanes", &doc); err != nil {
		return FactoryLanesDoc{}, err
	}
	return doc, nil
}

// Attention runs `attention --json`.
func (c *FactoryClient) Attention(ctx context.Context) (FactoryAttentionDoc, error) {
	var doc FactoryAttentionDoc
	if err := c.runJSON(ctx, "attention", &doc); err != nil {
		return FactoryAttentionDoc{}, err
	}
	return doc, nil
}

// Runs runs `runs --json`.
func (c *FactoryClient) Runs(ctx context.Context) (FactoryRunsDoc, error) {
	var doc FactoryRunsDoc
	if err := c.runJSON(ctx, "runs", &doc); err != nil {
		return FactoryRunsDoc{}, err
	}
	return doc, nil
}

// Queue runs `queue --json`.
func (c *FactoryClient) Queue(ctx context.Context) (FactoryQueueDoc, error) {
	var doc FactoryQueueDoc
	if err := c.runJSON(ctx, "queue", &doc); err != nil {
		return FactoryQueueDoc{}, err
	}
	return doc, nil
}

// History runs `history --json`.
func (c *FactoryClient) History(ctx context.Context) (FactoryHistoryDoc, error) {
	var doc FactoryHistoryDoc
	if err := c.runJSON(ctx, "history", &doc); err != nil {
		return FactoryHistoryDoc{}, err
	}
	return doc, nil
}

// Act runs `act <verb> <id> --json`, preview by default. With apply, Key is required and
// --apply --idempotency-key are sent. A timeout is an unknown outcome: the write may have
// landed, so resend with the same key. The adapter answers abacus.action.v1 (ActionResult
// or ActionError); a non-JSON or non-zero answer is an ActionError with outcome unknown
// only when the process was killed by the deadline.
func (c *FactoryClient) Act(ctx context.Context, req ActionRequest) (ActionResult, error) {
	if c.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, c.Timeout)
		defer cancel()
	}
	if err := req.Validate(); err != nil {
		return ActionResult{}, err
	}
	args := append([]string(nil), c.Command...)
	args = append(args, "act", string(req.Action), req.Issue, "--json")
	if req.Workflow != "" {
		args = append(args, "--workflow", req.Workflow)
	}
	if req.Reason != "" {
		args = append(args, "--reason", req.Reason)
	}
	if req.Host != "" {
		args = append(args, "--host", req.Host)
	}
	if req.Instance != "" {
		args = append(args, "--instance", req.Instance)
	}
	if req.Via != "" {
		args = append(args, "--via", req.Via)
	}
	if req.ExpectState != "" {
		args = append(args, "--expect-state", req.ExpectState)
	}
	if !req.DryRun {
		args = append(args, "--apply", "--idempotency-key", req.Key)
	}
	cmd := adapterCommand(ctx, args)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded || ctx.Err() == context.Canceled {
		return ActionResult{}, &ActionError{Schema: ActionSchema, Code: "timeout", Message: "adapter timed out; outcome unknown, resend with the same key", Outcome: OutcomeUnknown}
	}
	if err != nil {
		// Structured errors arrive on stdout even with exit 1; try them first.
		var ae ActionError
		if json.Unmarshal(stdout.Bytes(), &ae) == nil && ae.Code != "" {
			return ActionResult{}, &ae
		}
		return ActionResult{}, &ActionError{Schema: ActionSchema, Code: "failed", Message: strings.TrimSpace(stderr.String()), Outcome: OutcomeNotApplied}
	}
	var res ActionResult
	if err := json.Unmarshal(stdout.Bytes(), &res); err != nil {
		return ActionResult{}, &ActionError{Schema: ActionSchema, Code: "failed", Message: "adapter did not answer abacus.action.v1", Outcome: OutcomeNotApplied}
	}
	if res.Schema == "" {
		res.Schema = ActionSchema
	}
	return res, nil
}

func (c *FactoryClient) name() string {
	if len(c.Command) == 0 {
		return "factory adapter"
	}
	return c.Command[0]
}

func (c *FactoryClient) runJSON(ctx context.Context, verb string, out any) error {
	if len(c.Command) == 0 {
		return errors.New("factory adapter: no command configured")
	}
	args := append([]string(nil), c.Command...)
	flag := "--json"
	if verb == "doctor" {
		flag = "-json"
	}
	args = append(args, verb, flag)
	ctx, cancel := context.WithTimeout(ctx, c.Timeout)
	defer cancel()
	cmd := adapterCommand(ctx, args)
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	if err := cmd.Run(); err != nil {
		if ctx.Err() == context.DeadlineExceeded {
			return fmt.Errorf("factory adapter %s: timeout after %s", verb, c.Timeout)
		}
		if len(bytes.TrimSpace(stdout.Bytes())) == 0 {
			return fmt.Errorf("factory adapter %s: %v: %s", verb, err, strings.TrimSpace(stderr.String()))
		}
	}
	// An {error: {code, message}} document is the adapter saying it could not read.
	// Decoding it as the verb's own shape would turn that into an empty list.
	var failed struct {
		Error *ErrorBody `json:"error"`
	}
	if json.Unmarshal(stdout.Bytes(), &failed) == nil && failed.Error != nil {
		return &FactoryReadError{Verb: verb, Body: *failed.Error}
	}
	if err := json.Unmarshal(stdout.Bytes(), out); err != nil {
		return fmt.Errorf("factory adapter %s: unreadable JSON: %w", verb, err)
	}
	return nil
}

// ParseFactoryAdapter reads a factory_adapter value: a JSON list of words, the first the
// program. Empty clears it. No placeholders, no shell: each word stays one argument.
func ParseFactoryAdapter(val string) ([]string, error) {
	if strings.TrimSpace(val) == "" {
		return nil, nil
	}
	var words []*string
	const listError = `factory_adapter must be a JSON list of words, for example ["/path/to/factory-adapter.sh"]`
	if err := json.Unmarshal([]byte(val), &words); err != nil {
		return nil, errors.New(listError)
	}
	argv := make([]string, len(words))
	for i, w := range words {
		if w == nil {
			return nil, errors.New(listError)
		}
		argv[i] = *w
	}
	if len(argv) == 0 {
		return nil, errors.New("factory_adapter is empty")
	}
	if argv[0] == "" {
		return nil, errors.New("factory_adapter: the program (first word) is empty")
	}
	for i, w := range argv {
		if strings.IndexFunc(w, unicode.IsControl) >= 0 {
			return nil, fmt.Errorf("factory_adapter word %d holds a control character", i+1)
		}
	}
	return argv, nil
}

// adapterCommand is argv in its own process group: a timeout kills the adapter and
// everything it started, and Wait does not hang on a pipe a survivor still holds.
func adapterCommand(ctx context.Context, argv []string) *exec.Cmd {
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	_ = setProcessGroup(cmd)
	cmd.WaitDelay = 2 * time.Second
	return cmd
}
