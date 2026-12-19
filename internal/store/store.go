package store

import (
	"compress/gzip"
	"context"
	"crypto/rand"
	"embed"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed migrations/*.sql
var migrationFS embed.FS

type Store struct {
	Pool *pgxpool.Pool
}

func New(ctx context.Context, dsn string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(dsn)
	if err != nil {
		return nil, fmt.Errorf("parse dsn: %w", err)
	}
	cfg.MaxConns = 10
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		return nil, fmt.Errorf("ping db: %w", err)
	}
	return &Store{Pool: pool}, nil
}

func (s *Store) Migrate(ctx context.Context) error {
	if _, err := s.Pool.Exec(ctx, `CREATE TABLE IF NOT EXISTS schema_migrations (
		version TEXT PRIMARY KEY, applied_at TIMESTAMPTZ DEFAULT now())`); err != nil {
		return err
	}
	entries, err := fs.Glob(migrationFS, "migrations/*.sql")
	if err != nil {
		return err
	}
	sort.Strings(entries)
	for _, name := range entries {
		var exists bool
		if err := s.Pool.QueryRow(ctx,
			`SELECT EXISTS(SELECT 1 FROM schema_migrations WHERE version=$1)`, name).Scan(&exists); err != nil {
			return err
		}
		if exists {
			continue
		}
		sql, err := migrationFS.ReadFile(name)
		if err != nil {
			return err
		}
		tx, err := s.Pool.Begin(ctx)
		if err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, string(sql)); err != nil {
			_ = tx.Rollback(ctx)
			return fmt.Errorf("migration %s: %w", name, err)
		}
		if _, err := tx.Exec(ctx, `INSERT INTO schema_migrations (version) VALUES ($1)`, name); err != nil {
			_ = tx.Rollback(ctx)
			return err
		}
		if err := tx.Commit(ctx); err != nil {
			return err
		}
	}
	return nil
}

func NewID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		panic(err)
	}
	return hex.EncodeToString(b[:])
}

// ---- Companies ----

func (s *Store) EnsureCompany(ctx context.Context, name string) (string, error) {
	var id string
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO companies (name) VALUES ($1)
		ON CONFLICT (name) DO UPDATE SET name = EXCLUDED.name
		RETURNING id`, name).Scan(&id)
	return id, err
}

// ---- Tasks ----

type Task struct {
	ID           string    `json:"id"`
	CompanyID    string    `json:"company_id"`
	Name         string    `json:"name"`
	Goal         string    `json:"goal"`
	Status       string    `json:"status"`
	BudgetTokens int       `json:"budget_tokens"`
	BudgetTurns  int       `json:"budget_turns"`
	UsedTokens   int       `json:"used_tokens"`
	UsedTurns    int       `json:"used_turns"`
	CreatedAt    time.Time `json:"created_at"`
}

func (s *Store) CreateTask(ctx context.Context, t *Task) error {
	return s.Pool.QueryRow(ctx, `
		INSERT INTO tasks (company_id, name, goal, budget_tokens, budget_turns)
		VALUES ($1,$2,$3,$4,$5)
		RETURNING id, status, created_at`,
		t.CompanyID, t.Name, t.Goal, t.BudgetTokens, t.BudgetTurns).
		Scan(&t.ID, &t.Status, &t.CreatedAt)
}

func (s *Store) GetTask(ctx context.Context, id string) (*Task, error) {
	t := &Task{}
	err := s.Pool.QueryRow(ctx, `
		SELECT id, company_id, name, goal, status,
		       budget_tokens, budget_turns, used_tokens, used_turns, created_at
		FROM tasks WHERE id=$1`, id).
		Scan(&t.ID, &t.CompanyID, &t.Name, &t.Goal, &t.Status,
			&t.BudgetTokens, &t.BudgetTurns, &t.UsedTokens, &t.UsedTurns, &t.CreatedAt)
	if err == pgx.ErrNoRows {
		return nil, fmt.Errorf("task not found: %s", id)
	}
	return t, err
}

func (s *Store) ListTasks(ctx context.Context) ([]Task, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, company_id, name, goal, status,
		       budget_tokens, budget_turns, used_tokens, used_turns, created_at
		FROM tasks ORDER BY created_at DESC LIMIT 100`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Task
	for rows.Next() {
		var t Task
		if err := rows.Scan(&t.ID, &t.CompanyID, &t.Name, &t.Goal, &t.Status,
			&t.BudgetTokens, &t.BudgetTurns, &t.UsedTokens, &t.UsedTurns, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) SetTaskStatus(ctx context.Context, id, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE tasks SET status=$2 WHERE id=$1`, id, status)
	return err
}

// ---- Intents ----

type Intent struct {
	ID        string    `json:"id"`
	TaskID    string    `json:"task_id"`
	ParentID  *string   `json:"parent_id"`
	Title     string    `json:"title"`
	Rationale string    `json:"rationale"`
	AssetIDs  []string  `json:"asset_ids"`
	Status    string    `json:"status"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) CreateIntent(ctx context.Context, i *Intent) error {
	return s.Pool.QueryRow(ctx, `
		INSERT INTO intents (task_id, title, rationale, asset_ids)
		VALUES ($1,$2,$3,$4) RETURNING id, status, created_at`,
		i.TaskID, i.Title, i.Rationale, i.AssetIDs).
		Scan(&i.ID, &i.Status, &i.CreatedAt)
}

func (s *Store) SetIntentStatus(ctx context.Context, id, status string) error {
	_, err := s.Pool.Exec(ctx, `UPDATE intents SET status=$2 WHERE id=$1`, id, status)
	return err
}

// ---- Facts ----

func (s *Store) AddFact(ctx context.Context, taskID string, intentID *string, content, confidence string) (string, error) {
	var id string
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO facts (task_id, intent_id, content, confidence)
		VALUES ($1,$2,$3,$4) RETURNING id`, taskID, intentID, content, confidence).Scan(&id)
	return id, err
}

func (s *Store) RecentFacts(ctx context.Context, taskID string, n int) ([]string, error) {
	rows, err := s.Pool.Query(ctx,
		`SELECT content FROM facts WHERE task_id=$1 ORDER BY created_at DESC LIMIT $2`, taskID, n)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// ---- Findings ----

type Finding struct {
	ID          string    `json:"id"`
	TaskID      string    `json:"task_id"`
	IntentID    *string   `json:"intent_id"`
	Title       string    `json:"title"`
	Description string    `json:"description"`
	Severity    string    `json:"severity"`
	POELevel    string    `json:"poe_level"`
	Status      string    `json:"status"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *Store) CreateFinding(ctx context.Context, f *Finding) error {
	return s.Pool.QueryRow(ctx, `
		INSERT INTO findings (task_id, intent_id, title, description, severity, poe_level)
		VALUES ($1,$2,$3,$4,$5,$6) RETURNING id, status, created_at`,
		f.TaskID, f.IntentID, f.Title, f.Description, f.Severity, f.POELevel).
		Scan(&f.ID, &f.Status, &f.CreatedAt)
}

func (s *Store) ListFindings(ctx context.Context, taskID, severity string) ([]Finding, error) {
	q := `SELECT id, task_id, intent_id, title, description, severity, poe_level, status, created_at
	      FROM findings WHERE ($1='' OR task_id::text=$1)`
	args := []any{taskID}
	if severity != "" {
		q += ` AND severity=$2`
		args = append(args, severity)
	}
	q += ` ORDER BY created_at DESC LIMIT 200`
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Finding
	for rows.Next() {
		var f Finding
		if err := rows.Scan(&f.ID, &f.TaskID, &f.IntentID, &f.Title, &f.Description,
			&f.Severity, &f.POELevel, &f.Status, &f.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// ---- Evidence ----

type Evidence struct {
	ID          string    `json:"id"`
	TaskID      string    `json:"task_id"`
	ReqMethod   string    `json:"req_method"`
	ReqURL      string    `json:"req_url"`
	ReqHeaders  string    `json:"req_headers"`
	ReqBody     string    `json:"req_body"`
	RespStatus  int       `json:"resp_status"`
	RespHeaders string    `json:"resp_headers"`
	RespBody    string    `json:"resp_body"`
	CreatedAt   time.Time `json:"created_at"`
}

func (s *Store) AddEvidence(ctx context.Context, e *Evidence) (string, error) {
	var id string
	err := s.Pool.QueryRow(ctx, `
		INSERT INTO evidence (task_id, req_method, req_url, req_headers, req_body,
		                      resp_status, resp_headers, resp_body)
		VALUES ($1,$2,$3,$4,$5,$6,$7,$8) RETURNING id`,
		e.TaskID, e.ReqMethod, e.ReqURL, e.ReqHeaders, e.ReqBody,
		e.RespStatus, e.RespHeaders, e.RespBody).Scan(&id)
	return id, err
}

// AttachEvidence binds evidence to a finding and upgrades POE to proven only
// when the quoted text appears verbatim in the stored response body.
func (s *Store) AttachEvidence(ctx context.Context, findingID, evidenceID, quote string) (bool, error) {
	var body string
	if err := s.Pool.QueryRow(ctx, `SELECT resp_body FROM evidence WHERE id=$1`, evidenceID).Scan(&body); err != nil {
		return false, fmt.Errorf("evidence not found: %w", err)
	}
	quote = strings.TrimSpace(quote)
	if quote == "" || !strings.Contains(strings.ToLower(decompressIfAny(body)), strings.ToLower(quote)) {
		_, err := s.Pool.Exec(ctx,
			`UPDATE findings SET evidence_id=$2, poe_level='suspected' WHERE id=$1`, findingID, evidenceID)
		return false, err
	}
	_, err := s.Pool.Exec(ctx,
		`UPDATE findings SET evidence_id=$2, poe_level='proven', status='verified' WHERE id=$1`,
		findingID, evidenceID)
	return true, err
}

const maxQuoteBody = 2 << 20

func decompressIfAny(b string) string {
	if r, err := gzip.NewReader(strings.NewReader(b)); err == nil {
		if out, err := io.ReadAll(io.LimitReader(r, maxQuoteBody)); err == nil {
			return string(out)
		}
	}
	return b
}

func (s *Store) ListEvidence(ctx context.Context, taskID string) ([]Evidence, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, task_id, req_method, req_url, req_headers, req_body,
		       resp_status, resp_headers, resp_body, created_at
		FROM evidence WHERE task_id=$1 ORDER BY created_at DESC LIMIT 200`, taskID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Evidence
	for rows.Next() {
		var e Evidence
		if err := rows.Scan(&e.ID, &e.TaskID, &e.ReqMethod, &e.ReqURL, &e.ReqHeaders,
			&e.ReqBody, &e.RespStatus, &e.RespHeaders, &e.RespBody, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- Events ----

type Event struct {
	ID        int64          `json:"id"`
	TaskID    string         `json:"task_id"`
	Kind      string         `json:"kind"`
	Payload   map[string]any `json:"payload"`
	CreatedAt time.Time      `json:"created_at"`
}

func (s *Store) Emit(ctx context.Context, taskID, kind string, payload map[string]any) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO events (task_id, kind, payload) VALUES ($1,$2,$3)`,
		taskID, kind, payload)
	return err
}

func (s *Store) EventsAfter(ctx context.Context, taskID string, afterID int64, limit int) ([]Event, error) {
	rows, err := s.Pool.Query(ctx, `
		SELECT id, task_id, kind, payload, created_at
		FROM events WHERE task_id=$1 AND id>$2 ORDER BY id LIMIT $3`, taskID, afterID, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Event
	for rows.Next() {
		var e Event
		if err := rows.Scan(&e.ID, &e.TaskID, &e.Kind, &e.Payload, &e.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, e)
	}
	return out, rows.Err()
}

// ---- Planner overview ----

func (s *Store) GraphOverview(ctx context.Context, taskID string) (string, error) {
	b := []byte("INTENTS:\n")
	rows, err := s.Pool.Query(ctx,
		`SELECT status, title FROM intents WHERE task_id=$1 ORDER BY created_at LIMIT 50`, taskID)
	if err != nil {
		return "", err
	}
	for rows.Next() {
		var st, title string
		if err := rows.Scan(&st, &title); err != nil {
			break
		}
		b = append(b, fmt.Sprintf("- [%s] %s\n", st, title)...)
	}
	rows.Close()
	b = append(b, "FACTS:\n"...)
	fs2, _ := s.RecentFacts(ctx, taskID, 30)
	for _, f := range fs2 {
		b = append(b, "- "+f+"\n"...)
	}
	b = append(b, "FINDINGS:\n"...)
	fnd, _ := s.ListFindings(ctx, taskID, "")
	for _, f := range fnd {
		b = append(b, fmt.Sprintf("- [%s/%s] %s\n", f.Severity, f.POELevel, f.Title)...)
	}
	return string(b), nil
}

func (s *Store) Close() { s.Pool.Close() }
