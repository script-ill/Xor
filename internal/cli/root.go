package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/script-ill/xor/internal/engine"
	"github.com/script-ill/xor/internal/llm"
	"github.com/script-ill/xor/internal/server"
	"github.com/script-ill/xor/internal/store"
	"github.com/script-ill/xor/internal/tools"
)

var dbDSN string

func NewRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "xor",
		Short:         "Xor — autonomous penetration testing engine (CLI-first, self-hosted)",
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(cmd *cobra.Command, args []string) error {
			if dbDSN == "" {
				dbDSN = os.Getenv("XOR_DSN")
			}
			if dbDSN == "" {
				return fmt.Errorf("no database: pass --db or set XOR_DSN (postgres://user:pass@host:5432/xor)")
			}
			return nil
		},
	}
	root.PersistentFlags().StringVar(&dbDSN, "db", "", "PostgreSQL DSN (or XOR_DSN env)")

	root.AddCommand(
		newServeCmd(),
		newScopeCmd(),
		newTaskCmd(),
		newFindingsCmd(),
		newEvidenceCmd(),
		newApproveCmd(),
	)
	return root
}

func ctx() (context.Context, context.CancelFunc) {
	return signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
}

func connect() (*store.Store, error) {
	c, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	s, err := store.New(c, dbDSN)
	if err != nil {
		return nil, err
	}
	if err := s.Migrate(c); err != nil {
		s.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	return s, nil
}

func buildEngine(s *store.Store, provider, model, apiKey string) *engine.Engine {
	prov, err := llm.New(llm.Profile{Provider: provider, Model: model, APIKey: apiKey})
	if err != nil {
		fmt.Fprintf(os.Stderr, "xor: %v\n", err)
		os.Exit(1)
	}
	eng := &engine.Engine{Store: s, LLM: llm.Pool{prov}, Workers: 2, Guard: engine.NewGuard()}
	eng.HTTP = &tools.HTTPTool{}
	return eng
}

type scopeFlags struct {
	hosts, cidrs, denyHosts string
}

func addScopeFlags(cmd *cobra.Command, sf *scopeFlags) {
	cmd.Flags().StringVar(&sf.hosts, "scope-hosts", "", "comma-separated in-scope hosts/domains")
	cmd.Flags().StringVar(&sf.cidrs, "scope-cidrs", "", "comma-separated in-scope CIDRs")
	cmd.Flags().StringVar(&sf.denyHosts, "deny-hosts", "", "comma-separated forbidden hosts (never touched)")
}

func applyScope(eng *engine.Engine, taskID string, sf scopeFlags) {
	eng.SetScope(taskID, &engine.Scope{
		InScopeHosts: engine.SplitCSV(sf.hosts),
		InScopeCIDR:  engine.SplitCSV(sf.cidrs),
		DenyHosts:    engine.SplitCSV(sf.denyHosts),
	})
}

// ---- xor serve ----

func newServeCmd() *cobra.Command {
	var addr, provider, model, apiKey string
	var sf scopeFlags
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Run the engine + API server (SSE live stream, approvals API)",
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := ctx()
			defer cancel()
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()

			eng := buildEngine(s, provider, model, apiKey)
			start := func(taskID string) {
				applyScope(eng, taskID, sf)
				if status, err := eng.RunTask(ctx, taskID); err != nil {
					fmt.Fprintf(os.Stderr, "xor: task %s: %v\n", taskID, err)
				} else {
					fmt.Fprintf(os.Stderr, "xor: task %s finished: %s\n", taskID, status)
				}
			}
			// resume queued tasks from a previous run
			if tasks, err := s.ListTasks(ctx); err == nil {
				for _, t := range tasks {
					if t.Status == "queued" {
						go start(t.ID)
					}
				}
			}
			fmt.Fprintf(os.Stderr, "xor: listening on http://%s (llm=%s model=%s)\n", addr, provider, model)
			return http.ListenAndServe(addr, server.New(s, eng.Guard, func(_ context.Context, taskID string) { start(taskID) }))
		},
	}
	cmd.Flags().StringVar(&addr, "addr", "127.0.0.1:8787", "listen address")
	cmd.Flags().StringVar(&provider, "llm", os.Getenv("XOR_LLM_PROVIDER"), "provider: "+llmProviderList())
	cmd.Flags().StringVar(&model, "model", os.Getenv("XOR_LLM_MODEL"), "model name")
	cmd.Flags().StringVar(&apiKey, "api-key", os.Getenv("XOR_LLM_API_KEY"), "api key")
	addScopeFlags(cmd, &sf)
	return cmd
}

func llmProviderList() string {
	return "anthropic|openai|ollama|gemini|groq|deepseek|openrouter|mistral|together|xai"
}

// ---- xor scope ----

func newScopeCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "scope", Short: "Manage companies"}
	cmd.AddCommand(&cobra.Command{
		Use:   "ensure [name]",
		Short: "Create or get a company",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			name := "default"
			if len(args) == 1 {
				name = args[0]
			}
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()
			id, err := s.EnsureCompany(cmd.Context(), name)
			if err != nil {
				return err
			}
			fmt.Printf("company %s → %s\n", name, id)
			return nil
		},
	})
	return cmd
}

// ---- xor task ----

func newTaskCmd() *cobra.Command {
	cmd := &cobra.Command{Use: "task", Short: "Create and inspect tasks"}

	var company, goal string
	var budgetTokens, budgetTurns int
	var asJSON bool

	create := &cobra.Command{
		Use:   "create <name>",
		Short: "Create a task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if goal == "" {
				return fmt.Errorf("--goal is required")
			}
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()
			cid, err := s.EnsureCompany(cmd.Context(), company)
			if err != nil {
				return err
			}
			t := &store.Task{CompanyID: cid, Name: args[0], Goal: goal,
				BudgetTokens: budgetTokens, BudgetTurns: budgetTurns}
			if err := s.CreateTask(cmd.Context(), t); err != nil {
				return err
			}
			_ = s.Emit(cmd.Context(), t.ID, "task_created", map[string]any{"name": t.Name})
			if asJSON {
				return json.NewEncoder(os.Stdout).Encode(t)
			}
			fmt.Printf("task created: %s (status: %s)\n", t.ID, t.Status)
			return nil
		},
	}
	create.Flags().StringVar(&goal, "goal", "", "task goal (required)")
	create.Flags().StringVar(&company, "company", "default", "company name")
	create.Flags().IntVar(&budgetTokens, "budget-tokens", 0, "task token budget (0 = unlimited)")
	create.Flags().IntVar(&budgetTurns, "budget-turns", 0, "task turn budget (0 = unlimited)")
	create.Flags().BoolVar(&asJSON, "json", false, "output JSON")

	list := &cobra.Command{
		Use:   "list",
		Short: "List tasks",
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()
			tasks, err := s.ListTasks(cmd.Context())
			if err != nil {
				return err
			}
			if asJSON {
				return json.NewEncoder(os.Stdout).Encode(tasks)
			}
			fmt.Printf("%-38s %-22s %-8s %s\n", "ID", "NAME", "STATUS", "GOAL")
			for _, t := range tasks {
				fmt.Printf("%-38s %-22s %-8s %s\n", t.ID, t.Name, t.Status, t.Goal)
			}
			return nil
		},
	}
	list.Flags().BoolVar(&asJSON, "json", false, "output JSON")

	show := &cobra.Command{
		Use:   "show <task-id>",
		Short: "Show one task",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()
			t, err := s.GetTask(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if asJSON {
				return json.NewEncoder(os.Stdout).Encode(t)
			}
			fmt.Printf("id:      %s\nname:    %s\nstatus:  %s\ngoal:    %s\nbudget:  %d tokens / %d turns (used %d/%d)\ncreated: %s\n",
				t.ID, t.Name, t.Status, t.Goal, t.BudgetTokens, t.BudgetTurns,
				t.UsedTokens, t.UsedTurns, t.CreatedAt.Format(time.RFC3339))
			return nil
		},
	}
	show.Flags().BoolVar(&asJSON, "json", false, "output JSON")

	run := &cobra.Command{
		Use:   "run <task-id>",
		Short: "Run a task to completion (blocking, guard enforced)",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			ctx, cancel := ctx()
			defer cancel()
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()
			var sf scopeFlags
			eng := buildEngine(s, os.Getenv("XOR_LLM_PROVIDER"), os.Getenv("XOR_LLM_MODEL"), os.Getenv("XOR_LLM_API_KEY"))
			addScopeFlags(cmd, &sf)
			applyScope(eng, args[0], sf)
			status, err := eng.RunTask(ctx, args[0])
			if err != nil {
				return err
			}
			fmt.Printf("task finished: %s\n", status)
			return nil
		},
	}

	watch := &cobra.Command{
		Use:   "watch <task-id>",
		Short: "Stream a task's events live",
		Args:  cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, cancel := ctx()
			defer cancel()
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()
			var after int64
			for {
				events, err := s.EventsAfter(c, args[0], after, 100)
				if err != nil {
					return err
				}
				for _, ev := range events {
					after = ev.ID
					pb, _ := json.Marshal(ev.Payload)
					fmt.Printf("%s  %-18s %s\n", ev.CreatedAt.Format("15:04:05"), ev.Kind, string(pb))
				}
				select {
				case <-c.Done():
					return nil
				case <-time.After(time.Second):
				}
			}
		},
	}

	cmd.AddCommand(create, list, show, run, watch)
	return cmd
}

// ---- xor findings / evidence ----

func newFindingsCmd() *cobra.Command {
	var taskID, severity string
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "findings",
		Short: "List findings",
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()
			fs, err := s.ListFindings(cmd.Context(), taskID, severity)
			if err != nil {
				return err
			}
			if asJSON {
				return json.NewEncoder(os.Stdout).Encode(fs)
			}
			fmt.Printf("%-38s %-8s %-10s %-8s %s\n", "ID", "SEV", "POE", "STATUS", "TITLE")
			for _, f := range fs {
				id := f.ID
				if len(id) > 8 {
					id = id[:8]
				}
				fmt.Printf("%-38s %-8s %-10s %-8s %s\n", id, f.Severity, f.POELevel, f.Status, f.Title)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&taskID, "task", "", "task ID (optional)")
	cmd.Flags().StringVar(&severity, "severity", "", "filter: info|low|medium|high|critical")
	cmd.Flags().BoolVar(&asJSON, "json", false, "output JSON")
	return cmd
}

func newEvidenceCmd() *cobra.Command {
	var taskID string
	cmd := &cobra.Command{
		Use:   "evidence",
		Short: "List captured request/response evidence for a task",
		RunE: func(cmd *cobra.Command, args []string) error {
			if taskID == "" {
				return fmt.Errorf("--task is required")
			}
			s, err := connect()
			if err != nil {
				return err
			}
			defer s.Close()
			evs, err := s.ListEvidence(cmd.Context(), taskID)
			if err != nil {
				return err
			}
			for _, e := range evs {
				id := e.ID
				if len(id) > 8 {
					id = id[:8]
				}
				fmt.Printf("%s  %-7s %3d  %s\n", id, e.ReqMethod, e.RespStatus, e.ReqURL)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&taskID, "task", "", "task ID (required)")
	return cmd
}

// ---- xor approve (HTTP client against `xor serve`) ----

func newApproveCmd() *cobra.Command {
	var addr string
	cmd := &cobra.Command{Use: "approve", Short: "Handle pending approvals against a running `xor serve`"}
	cmd.PersistentFlags().StringVar(&addr, "addr", "http://127.0.0.1:8787", "xor server base URL")

	list := &cobra.Command{
		Use:   "list [task-id]",
		Short: "List pending approvals",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			url := addr + "/api/approvals"
			if len(args) == 1 {
				url += "?task=" + args[0]
			}
			b, err := httpGet(url)
			if err != nil {
				return err
			}
			fmt.Println(string(b))
			return nil
		},
	}

	decide := &cobra.Command{
		Use:   "decide <approval-id> <allow|deny>",
		Short: "Approve or deny a pending action",
		Args:  cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			approved := args[1] == "allow"
			body := fmt.Sprintf(`{"approved":%t}`, approved)
			b, err := httpPost(addr+"/api/approvals/"+args[0]+"/decide", body)
			if err != nil {
				return err
			}
			fmt.Printf("decision recorded: %s → %s  %s\n", args[0], args[1], string(b))
			return nil
		},
	}

	watch := &cobra.Command{
		Use:   "watch [task-id]",
		Short: "Poll pending approvals and prompt y/N for each",
		Args:  cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			c, cancel := ctx()
			defer cancel()
			var taskID string
			if len(args) == 1 {
				taskID = args[0]
			}
			seen := map[string]bool{}
			for {
				select {
				case <-c.Done():
					return nil
				default:
				}
				url := addr + "/api/approvals"
				if taskID != "" {
					url += "?task=" + taskID
				}
				if b, err := httpGet(url); err == nil {
					var pas []struct {
						ID      string `json:"ID"`
						TaskID  string `json:"TaskID"`
						Command string `json:"Command"`
						Reason  string `json:"Reason"`
					}
					if json.Unmarshal(b, &pas) == nil {
						for _, pa := range pas {
							if seen[pa.ID] {
								continue
							}
							seen[pa.ID] = true
							fmt.Printf("\n⚠ approval needed  %s\n  command: %s\n  reason:  %s\nallow? [y/N]: ",
								pa.ID, pa.Command, pa.Reason)
							var ans string
							_, _ = fmt.Scanln(&ans)
							approved := ans == "y" || ans == "Y" || ans == "yes"
							db, _ := json.Marshal(map[string]bool{"approved": approved})
							_, _ = httpPost(addr+"/api/approvals/"+pa.ID+"/decide", string(db))
						}
					}
				}
				time.Sleep(time.Second)
			}
		},
	}

	cmd.AddCommand(list, decide, watch)
	return cmd
}

func httpGet(url string) ([]byte, error) {
	c := &http.Client{Timeout: 10 * time.Second}
	resp, err := c.Get(url)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}

func httpPost(url, body string) ([]byte, error) {
	c := &http.Client{Timeout: 10 * time.Second}
	resp, err := c.Post(url, "application/json", bytes.NewReader([]byte(body)))
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	return io.ReadAll(io.LimitReader(resp.Body, 1<<20))
}
