package engine

import (
	"context"
	"fmt"
	"net"
	"strings"
	"sync"
	"time"

	"github.com/script-ill/xor/internal/store"
)

type Verdict int

const (
	Allow Verdict = iota
	NeedApproval
	Deny
)

func (v Verdict) String() string {
	switch v {
	case Allow:
		return "allow"
	case NeedApproval:
		return "need_approval"
	default:
		return "deny"
	}
}

type Scope struct {
	Company      string   `json:"company"`
	InScopeHosts []string `json:"in_scope_hosts"`
	InScopeCIDR  []string `json:"in_scope_cidr"`
	DenyHosts    []string `json:"deny_hosts"`
	DenyCIDR     []string `json:"deny_cidr"`
}

type PendingApproval struct {
	ID        string
	TaskID    string
	Command   string
	Reason    string
	Decision  chan Decision
	CreatedAt int64
}

type Decision struct {
	Approved bool
	By       string // human | rule | system
}

type Rule struct {
	Prefix  []string `json:"prefix"`
	Verdict Verdict  `json:"verdict"`
	Comment string   `json:"comment,omitempty"`
}

type Guard struct {
	mu         sync.Mutex
	scope      map[string]*Scope
	rules      []Rule
	pending    map[string]*PendingApproval
	nextID     int64
	timeoutSec int64
}

func NewGuard() *Guard {
	return &Guard{
		scope:      map[string]*Scope{},
		pending:    map[string]*PendingApproval{},
		timeoutSec: 900,
	}
}

func (g *Guard) SetScope(taskID string, s *Scope) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.scope[taskID] = s
}

func (g *Guard) SetRules(rules []Rule) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.rules = rules
}

func (g *Guard) Check(taskID, command string) (*PendingApproval, Verdict, error) {
	g.mu.Lock()
	defer g.mu.Unlock()

	sc, ok := g.scope[taskID]
	if !ok {
		return nil, Deny, fmt.Errorf("no scope registered for task %s — refusing to run", taskID)
	}
	toks := strings.Fields(command)
	for _, r := range g.rules {
		if matchesPrefix(toks, r.Prefix) {
			if r.Verdict == Allow {
				return nil, Allow, nil
			}
			return nil, Deny, fmt.Errorf("denied by rule: %v", r.Prefix)
		}
	}
	deny := append(append([]string{}, sc.DenyHosts...), sc.DenyCIDR...)
	for _, bad := range deny {
		if tokenHits(toks, bad) {
			return nil, Deny, fmt.Errorf("denied: command references out-of-bounds target %q", bad)
		}
	}
	if hosts := extractHosts(toks); len(hosts) > 0 {
		for _, h := range hosts {
			if !inScope(sc, h) {
				return nil, Deny, fmt.Errorf("host %q is outside declared scope", h)
			}
		}
	}
	if isReadOnly(toks) {
		return nil, Allow, nil
	}
	g.nextID++
	pa := &PendingApproval{
		ID:        fmt.Sprintf("ap-%d", g.nextID),
		TaskID:    taskID,
		Command:   command,
		Reason:    "not matched by any allow rule and not classified read-only",
		Decision:  make(chan Decision, 1),
		CreatedAt: nowSec(),
	}
	g.pending[pa.ID] = pa
	return pa, NeedApproval, nil
}

func (g *Guard) Await(ctx context.Context, pa *PendingApproval) (Decision, error) {
	t := time.After(time.Duration(g.timeoutSec) * time.Second)
	select {
	case d := <-pa.Decision:
		g.mu.Lock()
		delete(g.pending, pa.ID)
		g.mu.Unlock()
		return d, nil
	case <-t:
		g.mu.Lock()
		delete(g.pending, pa.ID)
		g.mu.Unlock()
		return Decision{Approved: false, By: "system"}, fmt.Errorf("approval timed out → denied")
	case <-ctx.Done():
		return Decision{}, ctx.Err()
	}
}

func (g *Guard) Decide(approvalID string, d Decision) bool {
	g.mu.Lock()
	pa, ok := g.pending[approvalID]
	g.mu.Unlock()
	if !ok {
		return false
	}
	pa.Decision <- d
	return true
}

func (g *Guard) Pending(taskID string) []*PendingApproval {
	g.mu.Lock()
	defer g.mu.Unlock()
	var out []*PendingApproval
	for _, pa := range g.pending {
		if taskID == "" || pa.TaskID == taskID {
			out = append(out, pa)
		}
	}
	return out
}

// guardedRun classifies then executes a command for a task.
func (e *Engine) guardedRun(ctx context.Context, t *store.Task, command string) (string, error) {
	pa, verdict, err := e.Guard.Check(t.ID, command)
	if err != nil {
		_ = e.Store.Emit(ctx, t.ID, "guard_denied", map[string]any{"command": command, "err": err.Error()})
		return "", err
	}
	switch verdict {
	case Allow:
		_ = e.Store.Emit(ctx, t.ID, "guard_allow", map[string]any{"command": command, "by": "rule"})
		return e.runCommand(ctx, command)
	case NeedApproval:
		_ = e.Store.Emit(ctx, t.ID, "approval_requested", map[string]any{"id": pa.ID, "command": command})
		d, err := e.Guard.Await(ctx, pa)
		if err != nil {
			return "", err
		}
		_ = e.Store.Emit(ctx, t.ID, "approval_decided", map[string]any{"id": pa.ID, "approved": d.Approved, "by": d.By})
		if !d.Approved {
			return "", fmt.Errorf("operator denied: %s", command)
		}
		return e.runCommand(ctx, command)
	default:
		return "", fmt.Errorf("denied")
	}
}

// ---- helpers ----

func matchesPrefix(toks, prefix []string) bool {
	if len(prefix) == 0 || len(prefix) > len(toks) {
		return false
	}
	for i, p := range prefix {
		if toks[i] != p {
			return false
		}
	}
	return true
}

func tokenHits(toks []string, target string) bool {
	for _, t := range toks {
		if t == target || strings.HasSuffix(t, "."+target) ||
			(strings.Contains(target, "/") && cidrContains(target, t)) {
			return true
		}
	}
	return false
}

func cidrContains(cidr, host string) bool {
	_, n, err := net.ParseCIDR(cidr)
	if err != nil {
		return false
	}
	ip := net.ParseIP(host)
	if ip == nil {
		return false
	}
	return n.Contains(ip)
}

func extractHosts(toks []string) []string {
	var out []string
	for _, t := range toks {
		if strings.HasPrefix(t, "-") || strings.Contains(t, "=") || strings.Contains(t, "/") {
			continue
		}
		if net.ParseIP(t) != nil || looksLikeDomain(t) {
			out = append(out, t)
		}
	}
	return out
}

func looksLikeDomain(s string) bool {
	if strings.Contains(s, "/") || strings.Contains(s, ":") || !strings.Contains(s, ".") {
		return false
	}
	parts := strings.Split(s, ".")
	last := parts[len(parts)-1]
	return len(last) >= 2 && !isNumber(last)
}

func isNumber(s string) bool {
	for _, c := range s {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}

func inScope(sc *Scope, host string) bool {
	ip := net.ParseIP(host)
	if ip != nil {
		for _, c := range sc.InScopeCIDR {
			if cidrContains(c, host) {
				return true
			}
		}
		return false
	}
	for _, deny := range sc.DenyHosts {
		if host == deny || strings.HasSuffix(host, "."+deny) {
			return false
		}
	}
	for _, h := range sc.InScopeHosts {
		if host == h || strings.HasSuffix(host, "."+h) {
			return true
		}
	}
	return false
}

var readOnlyTools = map[string]bool{
	"dig": true, "whois": true, "host": true, "nslookup": true,
	"httpx": true, "nuclei": true, "subfinder": true, "amass": true,
	"whatweb": true, "wafw00f": true,
}

func isReadOnly(toks []string) bool {
	if len(toks) == 0 {
		return false
	}
	if readOnlyTools[toks[0]] {
		return true
	}
	switch toks[0] {
	case "nmap":
		return true
	case "curl":
		for i, t := range toks {
			switch t {
			case "-d", "--data", "--data-raw", "--data-binary", "-F", "--form", "-T", "--upload-file":
				return false
			case "-X":
				if i+1 < len(toks) && isMutatingVerb(toks[i+1]) {
					return false
				}
			}
		}
		return true
	}
	return false
}

func isMutatingVerb(v string) bool {
	switch strings.ToUpper(v) {
	case "POST", "PUT", "PATCH", "DELETE":
		return true
	}
	return false
}

func nowSec() int64 { return time.Now().Unix() }

func SplitCSV(s string) []string {
	if s == "" {
		return nil
	}
	parts := strings.Split(s, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		p = strings.TrimSpace(p)
		if p != "" {
			out = append(out, p)
		}
	}
	return out
}
