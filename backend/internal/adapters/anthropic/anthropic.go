// Package anthropic implements ports.LLM with the Anthropic Messages API
// (decision 0002), using only the standard library: HTTP for requests and a
// small server-sent events reader for streaming.
//
// It never logs prompts or completions; errors carry the API's error type
// and message, which don't include request content.
package anthropic

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"math/rand/v2"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/ariel17/oracle/backend/internal/ports"
)

const (
	DefaultBaseURL   = "https://api.anthropic.com"
	APIVersion       = "2023-06-01"
	DefaultModel     = "claude-sonnet-5-5"
	DefaultMaxTokens = 1024
)

// ErrEmbeddingsUnsupported is returned by Embed: Anthropic has no embeddings
// model, and the MVP doesn't use embeddings (decision 0002).
var ErrEmbeddingsUnsupported = errors.New("anthropic: embeddings are not supported")

// APIError is an error response from the API.
type APIError struct {
	Status  int
	Type    string // e.g. "overloaded_error", "invalid_request_error"
	Message string

	retryAfter time.Duration // from the retry-after header, when present
}

func (e *APIError) Error() string {
	return fmt.Sprintf("anthropic: %d %s: %s", e.Status, e.Type, e.Message)
}

// retryable reports whether the request may succeed if sent again.
func (e *APIError) retryable() bool {
	return e.Status == http.StatusTooManyRequests || e.Status == 529 || e.Status >= 500
}

// Config configures the client.
type Config struct {
	APIKey     string
	BaseURL    string        // default DefaultBaseURL
	Model      string        // used when a request has none; default DefaultModel
	HTTPClient *http.Client  // default: a client without an overall timeout (streams are long)
	MaxRetries int           // retries for 429/5xx before any byte is streamed; default 2
	RetryBase  time.Duration // first backoff; default 500ms
	Metrics    ports.Metrics // nil: no metrics
}

// Client implements ports.LLM.
type Client struct {
	cfg Config
}

var _ ports.LLM = (*Client)(nil)

// New returns a client. It returns an error if no API key is set.
func New(cfg Config) (*Client, error) {
	if cfg.APIKey == "" {
		return nil, errors.New("anthropic: missing API key")
	}
	if cfg.BaseURL == "" {
		cfg.BaseURL = DefaultBaseURL
	}
	if cfg.Model == "" {
		cfg.Model = DefaultModel
	}
	if cfg.HTTPClient == nil {
		cfg.HTTPClient = &http.Client{}
	}
	if cfg.MaxRetries < 0 {
		cfg.MaxRetries = 0
	} else if cfg.MaxRetries == 0 {
		cfg.MaxRetries = 2
	}
	if cfg.RetryBase <= 0 {
		cfg.RetryBase = 500 * time.Millisecond
	}
	if cfg.Metrics == nil {
		cfg.Metrics = ports.NoopMetrics{}
	}
	return &Client{cfg: cfg}, nil
}

// ---------------------------------------------------------------- request body

type textBlock struct {
	Type         string        `json:"type"`
	Text         string        `json:"text"`
	CacheControl *cacheControl `json:"cache_control,omitempty"`
}

type cacheControl struct {
	Type string `json:"type"`
}

type apiMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type outputConfig struct {
	Format outputFormat `json:"format"`
}

type outputFormat struct {
	Type   string          `json:"type"`
	Schema json.RawMessage `json:"schema"`
}

type requestBody struct {
	Model        string        `json:"model"`
	MaxTokens    int           `json:"max_tokens"`
	System       []textBlock   `json:"system,omitempty"`
	Messages     []apiMessage  `json:"messages"`
	Stream       bool          `json:"stream,omitempty"`
	OutputConfig *outputConfig `json:"output_config,omitempty"`
}

// buildBody turns a port request into an API body. System messages become
// system blocks, and the last one is marked for prompt caching: callers put
// the long, stable context (the whole spec) there.
func (c *Client) buildBody(req ports.LLMRequest, stream bool, schema []byte) (requestBody, error) {
	b := requestBody{Model: req.Model, MaxTokens: req.MaxTokens, Stream: stream}
	if b.Model == "" {
		b.Model = c.cfg.Model
	}
	if b.MaxTokens <= 0 {
		b.MaxTokens = DefaultMaxTokens
	}
	for _, m := range req.Messages {
		switch m.Role {
		case ports.RoleSystem:
			b.System = append(b.System, textBlock{Type: "text", Text: m.Content})
		case ports.RoleUser, ports.RoleAssistant:
			b.Messages = append(b.Messages, apiMessage{Role: string(m.Role), Content: m.Content})
		default:
			return requestBody{}, fmt.Errorf("anthropic: unknown role %q", m.Role)
		}
	}
	if len(b.Messages) == 0 {
		return requestBody{}, errors.New("anthropic: request has no user or assistant messages")
	}
	if n := len(b.System); n > 0 {
		b.System[n-1].CacheControl = &cacheControl{Type: "ephemeral"}
	}
	if schema != nil {
		if !json.Valid(schema) {
			return requestBody{}, errors.New("anthropic: schema is not valid JSON")
		}
		b.OutputConfig = &outputConfig{Format: outputFormat{Type: "json_schema", Schema: schema}}
	}
	return b, nil
}

// ---------------------------------------------------------------- transport

// post sends body to /v1/messages, retrying retryable errors with backoff,
// and returns the response once its status is 200.
func (c *Client) post(ctx context.Context, body requestBody) (*http.Response, error) {
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, fmt.Errorf("anthropic: encode request: %w", err)
	}
	var lastErr error
	for attempt := 0; attempt <= c.cfg.MaxRetries; attempt++ {
		if attempt > 0 {
			c.cfg.Metrics.Add(ctx, ports.MetricLLMRetries, 1, ports.A("llm.model", modelAttr(body.Model)), ports.A("error.type", errorType(lastErr)))
			if err := sleep(ctx, c.backoff(attempt, lastErr)); err != nil {
				return nil, fmt.Errorf("anthropic: %w", err)
			}
		}
		resp, err := c.send(ctx, payload)
		if err != nil {
			if ctx.Err() != nil {
				return nil, fmt.Errorf("anthropic: %w", ctx.Err())
			}
			lastErr = fmt.Errorf("anthropic: send: %w", err)
			continue
		}
		if resp.StatusCode == http.StatusOK {
			return resp, nil
		}
		apiErr := readAPIError(resp)
		if !apiErr.retryable() {
			return nil, apiErr
		}
		lastErr = apiErr
	}
	return nil, lastErr
}

func (c *Client) send(ctx context.Context, payload []byte) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.cfg.BaseURL, "/")+"/v1/messages", bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("content-type", "application/json")
	req.Header.Set("x-api-key", c.cfg.APIKey)
	req.Header.Set("anthropic-version", APIVersion)
	return c.cfg.HTTPClient.Do(req)
}

// backoff is exponential with jitter, or the server's retry-after when given.
func (c *Client) backoff(attempt int, lastErr error) time.Duration {
	var apiErr *APIError
	if errors.As(lastErr, &apiErr) && apiErr.retryAfter > 0 {
		return apiErr.retryAfter
	}
	d := c.cfg.RetryBase << (attempt - 1)
	return d/2 + time.Duration(rand.Int64N(int64(d/2)+1))
}

func sleep(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}

func readAPIError(resp *http.Response) *APIError {
	defer resp.Body.Close()
	e := &APIError{Status: resp.StatusCode, Type: "http_error", Message: resp.Status}
	if s := resp.Header.Get("retry-after"); s != "" {
		if secs, err := strconv.Atoi(s); err == nil && secs >= 0 && secs <= 60 {
			e.retryAfter = time.Duration(secs) * time.Second
		}
	}
	var body struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10)); err == nil && json.Unmarshal(b, &body) == nil && body.Error.Type != "" {
		e.Type, e.Message = body.Error.Type, body.Error.Message
	}
	return e
}

// ---------------------------------------------------------------- ports.LLM

// Stream implements ports.LLM. Retries happen only before the first event;
// once text has been yielded, an error ends the stream.
func (c *Client) Stream(ctx context.Context, req ports.LLMRequest) iter.Seq2[string, error] {
	return func(yield func(string, error) bool) {
		body, err := c.buildBody(req, true, nil)
		if err != nil {
			yield("", err)
			return
		}
		ctx, cancel := context.WithCancel(ctx)
		defer cancel() // closes the connection if the caller stops early
		start := time.Now()
		var (
			use    usage
			endErr error
		)
		defer func() { c.observe(ctx, body.Model, "stream", start, endErr, use) }()
		yieldErr := func(err error) {
			endErr = err
			yield("", err)
		}
		resp, err := c.post(ctx, body)
		if err != nil {
			yieldErr(err)
			return
		}
		defer resp.Body.Close()

		for ev, err := range readSSE(resp.Body) {
			if err != nil {
				if ctx.Err() != nil {
					err = ctx.Err()
				}
				yieldErr(fmt.Errorf("anthropic: stream: %w", err))
				return
			}
			switch ev.name {
			case "content_block_delta":
				var d struct {
					Delta struct {
						Type string `json:"type"`
						Text string `json:"text"`
					} `json:"delta"`
				}
				if err := json.Unmarshal(ev.data, &d); err != nil {
					yieldErr(fmt.Errorf("anthropic: decode delta: %w", err))
					return
				}
				if d.Delta.Type == "text_delta" && d.Delta.Text != "" {
					if !yield(d.Delta.Text, nil) {
						return
					}
				}
			case "message_start":
				var m struct {
					Message struct {
						Usage usage `json:"usage"`
					} `json:"message"`
				}
				if json.Unmarshal(ev.data, &m) == nil {
					use = m.Message.Usage
				}
			case "message_delta":
				var m struct {
					Usage usage `json:"usage"`
				}
				if json.Unmarshal(ev.data, &m) == nil && m.Usage.OutputTokens > 0 {
					use.OutputTokens = m.Usage.OutputTokens
				}
			case "error":
				yieldErr(streamError(ev.data))
				return
			case "message_stop":
				return
			}
		}
		if ctx.Err() != nil {
			yieldErr(fmt.Errorf("anthropic: %w", ctx.Err()))
			return
		}
		yieldErr(errors.New("anthropic: stream ended without message_stop"))
	}
}

func streamError(data []byte) error {
	var e struct {
		Error struct {
			Type    string `json:"type"`
			Message string `json:"message"`
		} `json:"error"`
	}
	_ = json.Unmarshal(data, &e)
	return &APIError{Status: http.StatusOK, Type: e.Error.Type, Message: e.Error.Message}
}

// Structured implements ports.LLM with JSON outputs: the API constrains
// decoding to schema, and the result is checked to be valid JSON anyway.
func (c *Client) Structured(ctx context.Context, req ports.LLMRequest, schema []byte) ([]byte, error) {
	start := time.Now()
	out, use, model, err := c.structured(ctx, req, schema)
	if model != "" {
		c.observe(ctx, model, "structured", start, err, use)
	}
	return out, err
}

func (c *Client) structured(ctx context.Context, req ports.LLMRequest, schema []byte) ([]byte, usage, string, error) {
	if schema == nil {
		return nil, usage{}, "", errors.New("anthropic: Structured needs a schema")
	}
	body, err := c.buildBody(req, false, schema)
	if err != nil {
		return nil, usage{}, "", err
	}
	model := body.Model
	resp, err := c.post(ctx, body)
	if err != nil {
		return nil, usage{}, model, err
	}
	defer resp.Body.Close()
	var out struct {
		StopReason string `json:"stop_reason"`
		Usage      usage  `json:"usage"`
		Content    []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		if ctx.Err() != nil {
			return nil, out.Usage, model, fmt.Errorf("anthropic: %w", ctx.Err())
		}
		return nil, out.Usage, model, fmt.Errorf("anthropic: decode response: %w", err)
	}
	if out.StopReason == "max_tokens" {
		return nil, out.Usage, model, errors.New("anthropic: structured output truncated at max_tokens")
	}
	for _, block := range out.Content {
		if block.Type == "text" {
			if !json.Valid([]byte(block.Text)) {
				return nil, out.Usage, model, errors.New("anthropic: structured output is not valid JSON")
			}
			return []byte(block.Text), out.Usage, model, nil
		}
	}
	return nil, out.Usage, model, fmt.Errorf("anthropic: no text block in response (stop reason %q)", out.StopReason)
}

// Embed implements ports.LLM. See ErrEmbeddingsUnsupported.
func (c *Client) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return nil, ErrEmbeddingsUnsupported
}

// ---------------------------------------------------------------- SSE

type sseEvent struct {
	name string
	data []byte
}

// readSSE yields server-sent events from r. Comments and unknown fields are
// ignored; multiple data lines are joined with newlines.
func readSSE(r io.Reader) iter.Seq2[sseEvent, error] {
	return func(yield func(sseEvent, error) bool) {
		sc := bufio.NewScanner(r)
		sc.Buffer(make([]byte, 64<<10), 1<<20)
		var ev sseEvent
		var data [][]byte
		for sc.Scan() {
			line := sc.Bytes()
			if len(line) == 0 {
				if ev.name != "" || len(data) > 0 {
					ev.data = bytes.Join(data, []byte("\n"))
					if ev.name == "" {
						ev.name = "message"
					}
					if !yield(ev, nil) {
						return
					}
				}
				ev, data = sseEvent{}, nil
				continue
			}
			if line[0] == ':' {
				continue
			}
			field, value, _ := bytes.Cut(line, []byte(":"))
			value = bytes.TrimPrefix(value, []byte(" "))
			switch string(field) {
			case "event":
				ev.name = string(value)
			case "data":
				data = append(data, append([]byte(nil), value...))
			}
		}
		if err := sc.Err(); err != nil {
			yield(sseEvent{}, err)
		}
	}
}

// ---------------------------------------------------------------- metrics

// usage is the token accounting of a response.
type usage struct {
	InputTokens              int64 `json:"input_tokens"`
	OutputTokens             int64 `json:"output_tokens"`
	CacheReadInputTokens     int64 `json:"cache_read_input_tokens"`
	CacheCreationInputTokens int64 `json:"cache_creation_input_tokens"`
}

// observe records one request's duration and tokens (decision 0004).
func (c *Client) observe(ctx context.Context, model, op string, start time.Time, err error, u usage) {
	m := modelAttr(model)
	attrs := []ports.Attr{ports.A("llm.model", m), ports.A("llm.operation", op)}
	if err != nil {
		attrs = append(attrs, ports.A("error.type", errorType(err)))
	}
	c.cfg.Metrics.Record(ctx, ports.MetricLLMDuration, time.Since(start).Seconds(), attrs...)
	for typ, n := range map[string]int64{
		"input": u.InputTokens, "output": u.OutputTokens,
		"cache_read": u.CacheReadInputTokens, "cache_write": u.CacheCreationInputTokens,
	} {
		if n > 0 {
			c.cfg.Metrics.Add(ctx, ports.MetricLLMTokens, n, ports.A("llm.model", m), ports.A("llm.token.type", typ))
		}
	}
}

// errorType classifies err for the error.type attribute.
func errorType(err error) string {
	var apiErr *APIError
	switch {
	case err == nil:
		return "none"
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
		return ports.ErrorType(err)
	case errors.As(err, &apiErr):
		switch {
		case apiErr.Status == http.StatusTooManyRequests:
			return "rate_limited"
		case apiErr.Status == 529 || apiErr.Type == "overloaded_error":
			return "overloaded"
		case apiErr.Status >= 500:
			return "server"
		case apiErr.Status == http.StatusOK:
			return "stream"
		default:
			return "client"
		}
	default:
		return "transport"
	}
}

// modelAttr keeps model ids within the attribute rules; anything unexpected
// becomes "other".
func modelAttr(model string) string {
	if ports.ValidateMeasurement(ports.MetricLLMTokens, ports.Counter, []ports.Attr{ports.A("llm.model", model)}) != nil {
		return "other"
	}
	return model
}
