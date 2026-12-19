package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"github.com/script-ill/xor/internal/llm"
	"github.com/script-ill/xor/internal/store"
	"github.com/script-ill/xor/internal/tools"
)

const workerSystem = `You are a worker in an autonomous penetration testing engine. You execute exactly ONE intent.
Known facts are given. Choose your action:
- "http": a single, precise HTTP request (best for proving web vulnerabilities; recorded as evidence).
- "command": a single shell command (recon tools: nmap, nuclei, httpx, dig, subfinder, curl).
Rules:
- Prefer http for web targets: it is captured as evidence and can prove findings.
- Never destructive: no DoS, no brute-force floods, no rm. Stay strictly inside the declared scope.
- If you claim a vulnerability, you MUST include "quote": a VERBATIM excerpt (<=200 chars) copied
  from the expected response body that proves it. Xor verifies the quote against the captured
  response; unmatchable quotes keep the finding at 'suspected' instead of 'proven'.
- Output ONLY JSON, no markdown:
{"action":"http","method":"GET","url":"...","headers":{},"body":"","fact":"...","finding":null}
or
{"action":"command","command":"...","fact":"...","finding":null}
"finding" (only when justified): {"title":"...","severity":"info|low|medium|high|critical","description":"...","quote":"..."}`

type workerFinding struct {
	Title       string `json:"title"`
	Severity    string `json:"severity"`
	Description string `json:"description"`
	Quote       string `json:"quote"`
}

type workerOut struct {
	Action  string            `json:"action"`
	Command string            `json:"command"`
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
	Fact    string            `json:"fact"`
	Finding *workerFinding    `json:"finding"`
}

func (e *Engine) runWorker(ctx context.Context, t *store.Task, intent *store.Intent) error {
	facts, _ := e.Store.RecentFacts(ctx, t.ID, 20)
	prompt := fmt.Sprintf("GOAL:\n%s\n\nINTENT: %s\n(%s)\n\nKNOWN FACTS:\n%s\n\nPropose your single action.",
		t.Goal, intent.Title, intent.Rationale, strings.Join(facts, "\n"))

	resp, err := e.LLM.Complete(ctx, workerSystem, []llm.Message{{Role: "user", Content: prompt}})
	if err != nil {
		return fmt.Errorf("worker llm: %w", err)
	}
	e.addUsage(t, resp)

	var out workerOut
	if err := json.Unmarshal([]byte(extractJSON(resp.Text)), &out); err != nil {
		return fmt.Errorf("worker returned unparseable output: %w", err)
	}
	if out.Action == "" && strings.TrimSpace(out.Command) == "" {
		return fmt.Errorf("worker proposed no action")
	}

	var (
		exchange *tools.Exchange
		toolOut  string
		runErr   error
	)
	switch strings.ToLower(out.Action) {
	case "http":
		if e.HTTP == nil {
			runErr = fmt.Errorf("http tool unavailable")
			break
		}
		exchange, runErr = e.HTTP.Run(ctx, tools.HTTPArgs{
			Method: out.Method, URL: out.URL, Headers: out.Headers, Body: out.Body,
		})
		if exchange != nil {
			toolOut = fmt.Sprintf("HTTP %d\n%s", exchange.RespStatus, firstLine(exchange.RespBody))
		}
	default:
		toolOut, runErr = e.guardedRun(ctx, t, out.Command)
	}
	if runErr != nil {
		toolOut += "\n[error] " + runErr.Error()
	}

	fact := out.Fact
	if strings.TrimSpace(fact) == "" {
		fact = fmt.Sprintf("action %q → %s", out.Action, firstLine(toolOut))
	}
	if fid, err := e.Store.AddFact(ctx, t.ID, &intent.ID, fact, "medium"); err == nil {
		_ = e.Store.Emit(ctx, t.ID, "fact_added", map[string]any{"id": fid, "content": fact})
	}

	if out.Finding != nil {
		f := &store.Finding{
			TaskID: t.ID, IntentID: &intent.ID,
			Title: out.Finding.Title, Description: out.Finding.Description,
			Severity: orDefault(out.Finding.Severity, "medium"), POELevel: "suspected",
		}
		if err := e.Store.CreateFinding(ctx, f); err == nil {
			if exchange != nil {
				ev := &store.Evidence{
					TaskID: t.ID, ReqMethod: exchange.ReqMethod, ReqURL: exchange.ReqURL,
					ReqHeaders: exchange.ReqHeaders, ReqBody: exchange.ReqBody,
					RespStatus: exchange.RespStatus, RespHeaders: exchange.RespHeaders, RespBody: exchange.RespBody,
				}
				if evid, err := e.Store.AddEvidence(ctx, ev); err == nil {
					if proven, _ := e.Store.AttachEvidence(ctx, f.ID, evid, out.Finding.Quote); proven {
						f.POELevel = "proven"
					}
				}
			}
			_ = e.Store.Emit(ctx, t.ID, "finding_added",
				map[string]any{"id": f.ID, "title": f.Title, "severity": f.Severity, "poe": f.POELevel})
		}
	}
	return nil
}

// runCommand executes a shell command with a hard timeout and output cap.
// Full human-in-the-loop gating happens in guardedRun before this is reached.
func (e *Engine) runCommand(ctx context.Context, command string) (string, error) {
	low := strings.ToLower(command)
	for _, bad := range []string{"rm -rf /", "mkfs", "dd if=", ":(){", "shutdown", "reboot"} {
		if strings.Contains(low, bad) {
			return "", fmt.Errorf("command refused by guard: %s", command)
		}
	}
	cctx, cancel := context.WithTimeout(ctx, 120*time.Second)
	defer cancel()
	c := exec.CommandContext(cctx, "bash", "-c", command)
	if e.ProxyAddr != "" {
		c.Env = append(os.Environ(),
			"HTTP_PROXY=http://"+e.ProxyAddr, "HTTPS_PROXY=http://"+e.ProxyAddr)
		if e.CAFile != "" {
			c.Env = append(c.Env, "SSL_CERT_FILE="+e.CAFile)
		}
	}
	out, err := c.CombinedOutput()
	return truncate(string(out), 8192), err
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "\n…[truncated]"
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	if s == "" {
		return "(no output)"
	}
	return s
}

func orDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
