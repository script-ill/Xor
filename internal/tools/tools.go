package tools

import (
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"
)

// Exchange is one captured request/response pair (evidence-ready).
type Exchange struct {
	ReqMethod   string `json:"req_method"`
	ReqURL      string `json:"req_url"`
	ReqHeaders  string `json:"req_headers"`
	ReqBody     string `json:"req_body"`
	RespStatus  int    `json:"resp_status"`
	RespHeaders string `json:"resp_headers"`
	RespBody    string `json:"resp_body"`
}

type HTTPArgs struct {
	Method  string            `json:"method"`
	URL     string            `json:"url"`
	Headers map[string]string `json:"headers"`
	Body    string            `json:"body"`
}

// HTTPTool executes a single HTTP request. When CAFile points at the
// recording CA, TLS trusts only that CA (pinning, not verify-disable).
type HTTPTool struct {
	CAFile string
}

func (t *HTTPTool) Run(ctx context.Context, a HTTPArgs) (*Exchange, error) {
	if a.Method == "" {
		a.Method = "GET"
	}
	u, err := url.Parse(a.URL)
	if err != nil {
		return nil, fmt.Errorf("bad url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return nil, fmt.Errorf("only http/https allowed")
	}
	req, err := http.NewRequestWithContext(ctx, a.Method, a.URL, strings.NewReader(a.Body))
	if err != nil {
		return nil, err
	}
	for k, v := range a.Headers {
		req.Header.Set(k, v)
	}
	tlsCfg := &tls.Config{}
	if t.CAFile != "" {
		if pool := CApool(t.CAFile); pool != nil {
			tlsCfg.RootCAs = pool
		}
	}
	client := &http.Client{
		Timeout:   60 * time.Second,
		Transport: &http.Transport{TLSClientConfig: tlsCfg},
		CheckRedirect: func(req *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return fmt.Errorf("too many redirects")
			}
			return nil
		},
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 256*1024))
	return &Exchange{
		ReqMethod:   a.Method,
		ReqURL:      a.URL,
		ReqHeaders:  headerDump(req.Header),
		ReqBody:     a.Body,
		RespStatus:  resp.StatusCode,
		RespHeaders: headerDump(resp.Header),
		RespBody:    string(body),
	}, nil
}

func headerDump(h http.Header) string {
	b, _ := json.Marshal(h)
	return string(b)
}

func CApool(caFile string) *x509.CertPool {
	pem, err := os.ReadFile(caFile)
	if err != nil {
		return nil
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(pem) {
		return nil
	}
	return pool
}
