package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strings"
	"time"
)

type Message struct {
	Role    string // system | user | assistant
	Content string
}

type Response struct {
	Text      string
	TokensIn  int
	TokensOut int
}

// Profile describes one LLM endpoint. Provider presets fill BaseURL.
type Profile struct {
	Name     string `json:"name"`
	Provider string `json:"provider"` // anthropic|openai|ollama|gemini|groq|deepseek|openrouter|mistral|together|xai|custom
	Model    string `json:"model"`
	BaseURL  string `json:"base_url"`
	APIKey   string `json:"-"`
}

// Presets maps provider -> default base URL. Every provider except anthropic
// speaks OpenAI chat completions, so free tiers (gemini/groq/deepseek/
// openrouter) and local Ollama all work through the same client.
var Presets = map[string]string{
	"anthropic":  "https://api.anthropic.com",
	"openai":     "https://api.openai.com/v1",
	"ollama":     "http://127.0.0.1:11434/v1",
	"gemini":     "https://generativelanguage.googleapis.com/v1beta/openai",
	"groq":       "https://api.groq.com/openai/v1",
	"deepseek":   "https://api.deepseek.com/v1",
	"openrouter": "https://openrouter.ai/api/v1",
	"mistral":    "https://api.mistral.ai/v1",
	"together":   "https://api.together.xyz/v1",
	"xai":        "https://api.x.ai/v1",
}

func FreeProviders() []string {
	return []string{"gemini", "groq", "deepseek", "openrouter", "ollama", "mistral"}
}

type Provider interface {
	Complete(ctx context.Context, system string, msgs []Message) (Response, error)
}

func New(p Profile) (Provider, error) {
	p.Provider = strings.ToLower(strings.TrimSpace(p.Provider))
	base, known := Presets[p.Provider]
	if p.BaseURL == "" {
		if !known {
			return nil, fmt.Errorf("unknown provider %q (known: %v — or set base_url for any OpenAI-compatible endpoint)",
				p.Provider, knownKeys())
		}
		p.BaseURL = base
	}
	if p.Model == "" {
		return nil, fmt.Errorf("model is required for provider %q", p.Provider)
	}
	if p.Provider == "anthropic" {
		return &anthropic{p}, nil
	}
	return &openai{p}, nil
}

func knownKeys() []string {
	out := make([]string, 0, len(Presets))
	for k := range Presets {
		out = append(out, k)
	}
	return out
}

// ---- anthropic ----

type anthropic struct{ p Profile }

func (a *anthropic) Complete(ctx context.Context, system string, msgs []Message) (Response, error) {
	type m struct {
		Role    string `json:"role"`
		Content string `json:"content"`
	}
	am := make([]m, 0, len(msgs))
	for _, x := range msgs {
		if x.Role != "system" {
			am = append(am, m{x.Role, x.Content})
		}
	}
	body, _ := json.Marshal(map[string]any{
		"model": a.p.Model, "max_tokens": 4096, "system": system, "messages": am,
	})
	req, err := http.NewRequestWithContext(ctx, "POST",
		strings.TrimRight(a.p.BaseURL, "/")+"/v1/messages", bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	req.Header.Set("x-api-key", a.p.APIKey)
	req.Header.Set("anthropic-version", "2023-06-01")
	req.Header.Set("content-type", "application/json")
	return do(req)
}

// ---- openai-compatible (openai, ollama, gemini, groq, deepseek, openrouter, mistral, together, xai, custom) ----

type openai struct{ p Profile }

func (o *openai) Complete(ctx context.Context, system string, msgs []Message) (Response, error) {
	ms := []map[string]string{}
	if system != "" {
		ms = append(ms, map[string]string{"role": "system", "content": system})
	}
	for _, x := range msgs {
		ms = append(ms, map[string]string{"role": x.Role, "content": x.Content})
	}
	body, _ := json.Marshal(map[string]any{"model": o.p.Model, "messages": ms})
	req, err := http.NewRequestWithContext(ctx, "POST",
		strings.TrimRight(o.p.BaseURL, "/")+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Response{}, err
	}
	if o.p.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+o.p.APIKey)
	}
	req.Header.Set("content-type", "application/json")
	return do(req)
}

// ---- shared ----

func do(req *http.Request) (Response, error) {
	client := &http.Client{Timeout: 300 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		return Response{}, err
	}
	defer resp.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode >= 300 {
		return Response{}, fmt.Errorf("llm http %d: %s", resp.StatusCode, truncate(string(raw), 500))
	}
	var out Response
	var j struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
		Usage struct {
			InputTokens      int `json:"input_tokens"`
			OutputTokens     int `json:"output_tokens"`
			PromptTokens     int `json:"prompt_tokens"`
			CompletionTokens int `json:"completion_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(raw, &j); err != nil {
		return Response{}, fmt.Errorf("llm decode: %w", err)
	}
	switch {
	case len(j.Content) > 0:
		out.Text = j.Content[0].Text
		out.TokensIn = j.Usage.InputTokens
		out.TokensOut = j.Usage.OutputTokens
	case len(j.Choices) > 0:
		out.Text = j.Choices[0].Message.Content
		out.TokensIn = j.Usage.PromptTokens
		out.TokensOut = j.Usage.CompletionTokens
	}
	return out, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// Pool: ordered profiles, first success wins (failover).
type Pool []Provider

func (p Pool) Complete(ctx context.Context, system string, msgs []Message) (Response, error) {
	var lastErr error
	for _, prov := range p {
		r, err := prov.Complete(ctx, system, msgs)
		if err == nil {
			return r, nil
		}
		lastErr = err
	}
	return Response{}, lastErr
}
