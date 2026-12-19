package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/script-ill/xor/internal/llm"
	"github.com/script-ill/xor/internal/store"
)

type plannedIntent struct {
	Title     string `json:"title"`
	Rationale string `json:"rationale"`
}

type plan struct {
	Done    bool            `json:"done"`
	Summary string          `json:"summary"`
	Intents []plannedIntent `json:"intents"`
}

const plannerSystem = `You are the planner of an autonomous penetration testing engine.
You receive a goal and the current state of the exploration graph (facts, past intents, findings).
Decide the next 0-3 concrete testing intents. Each intent must be a single, actionable step
that a worker can execute with shell tools or one HTTP request (recon, enumeration, a specific probe).
Rules:
- Do not repeat intents already done unless you have a new angle for them.
- If the goal is adequately covered by the existing facts/findings, return done=true with a summary.
- Stay strictly inside the declared scope.
- Output ONLY a JSON object, no markdown, in this exact shape:
{"done":false,"summary":"...","intents":[{"title":"...","rationale":"..."}]}`

func (e *Engine) planOnce(ctx context.Context, t *store.Task) (*plan, error) {
	overview, err := e.Store.GraphOverview(ctx, t.ID)
	if err != nil {
		return nil, err
	}
	user := fmt.Sprintf("GOAL:\n%s\n\nCURRENT STATE:\n%s\n\nBudget used: %d/%d turns.",
		t.Goal, overview, t.UsedTurns, t.BudgetTurns)
	resp, err := e.LLM.Complete(ctx, plannerSystem, []llm.Message{{Role: "user", Content: user}})
	if err != nil {
		return nil, err
	}
	e.addUsage(t, resp)
	return parsePlan(resp.Text)
}

func parsePlan(text string) (*plan, error) {
	var p plan
	if err := json.Unmarshal([]byte(extractJSON(text)), &p); err != nil {
		return nil, fmt.Errorf("planner returned unparseable output: %w\n---\n%s", err, text)
	}
	return &p, nil
}

func extractJSON(text string) string {
	s := strings.TrimSpace(text)
	if i := strings.Index(s, "{"); i >= 0 {
		if j := strings.LastIndex(s, "}"); j > i {
			s = s[i : j+1]
		}
	}
	return s
}
