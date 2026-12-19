package engine

import (
	"context"
	"log/slog"
	"sync"

	"github.com/script-ill/xor/internal/llm"
	"github.com/script-ill/xor/internal/store"
	"github.com/script-ill/xor/internal/tools"
)

type Engine struct {
	Store     *store.Store
	LLM       llm.Pool
	Workers   int
	Guard     *Guard
	CAFile    string
	ProxyAddr string
	HTTP      *tools.HTTPTool
}

func (e *Engine) SetScope(taskID string, sc *Scope) { e.Guard.SetScope(taskID, sc) }

// RunTask drives one task to completion: planner round → dispatch intents →
// workers execute → write-back → next round, until the planner says done or
// the budget runs out.
func (e *Engine) RunTask(ctx context.Context, taskID string) (string, error) {
	for {
		t, err := e.Store.GetTask(ctx, taskID)
		if err != nil {
			return "failed", err
		}
		switch t.Status {
		case "done", "timeout", "failed":
			return t.Status, nil
		}
		if (t.BudgetTurns > 0 && t.UsedTurns >= t.BudgetTurns) ||
			(t.BudgetTokens > 0 && t.UsedTokens >= t.BudgetTokens) {
			_ = e.Store.SetTaskStatus(ctx, t.ID, "timeout")
			_ = e.Store.Emit(ctx, t.ID, "task_wrapup", map[string]any{"reason": "budget exhausted"})
			return "timeout", nil
		}

		p, err := e.planOnce(ctx, t)
		if err != nil {
			slog.Error("planner", "task", t.ID, "err", err)
			_ = e.Store.SetTaskStatus(ctx, t.ID, "failed")
			return "failed", err
		}
		_ = e.Store.Emit(ctx, t.ID, "planner_round",
			map[string]any{"done": p.Done, "summary": p.Summary, "intents": len(p.Intents)})

		if p.Done || len(p.Intents) == 0 {
			_ = e.Store.SetTaskStatus(ctx, t.ID, "done")
			_ = e.Store.Emit(ctx, t.ID, "task_done", map[string]any{"summary": p.Summary})
			return "done", nil
		}

		if len(p.Intents) > 3 {
			p.Intents = p.Intents[:3]
		}
		var wg sync.WaitGroup
		for _, pi := range p.Intents {
			in := &store.Intent{TaskID: t.ID, Title: pi.Title, Rationale: pi.Rationale}
			if err := e.Store.CreateIntent(ctx, in); err != nil {
				return "failed", err
			}
			_ = e.Store.Emit(ctx, t.ID, "intent_created", map[string]any{"id": in.ID, "title": in.Title})
			wg.Add(1)
			go func(intent store.Intent, task store.Task) {
				defer wg.Done()
				if err := e.runWorker(ctx, &task, &intent); err != nil {
					slog.Warn("worker", "task", task.ID, "intent", intent.Title, "err", err)
					_ = e.Store.SetIntentStatus(ctx, intent.ID, "failed")
					_ = e.Store.Emit(ctx, task.ID, "intent_failed",
						map[string]any{"id": intent.ID, "title": intent.Title, "err": err.Error()})
					return
				}
				_ = e.Store.SetIntentStatus(ctx, intent.ID, "done")
				_ = e.Store.Emit(ctx, task.ID, "intent_done",
					map[string]any{"id": intent.ID, "title": intent.Title})
			}(*in, *t)
		}
		wg.Wait()
		// write-back happened → next loop iteration wakes the planner again
	}
}

func (e *Engine) addUsage(t *store.Task, r llm.Response) {
	if r.TokensIn+r.TokensOut == 0 {
		return
	}
	_, _ = e.Store.Pool.Exec(context.Background(),
		`UPDATE tasks SET used_tokens = used_tokens + $2, used_turns = used_turns + 1 WHERE id=$1`,
		t.ID, r.TokensIn+r.TokensOut)
}
