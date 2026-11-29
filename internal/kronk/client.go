// Package kronk is an HTTP client for the Kronk model server OpenAI-compatible APIs.
//
// It calls /v1/embeddings and /v1/chat/completions against a self-hosted Kronk instance
// (default http://127.0.0.1:11435). Optional bearer auth is supported when the server
// runs in a protected authorization mode.
package kronk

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

// Client talks to a Kronk model server.
type Client struct {
	baseURL    string
	token      string
	httpClient *http.Client
}

// New builds a client. baseURL should have no trailing slash (e.g. http://127.0.0.1:11435).
func New(baseURL, token string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"),
		token:   token,
		httpClient: &http.Client{
			Timeout: 10 * time.Minute,
		},
	}
}

type embeddingRequest struct {
	Model    string   `json:"model"`
	Input    []string `json:"input"`
	Truncate bool     `json:"truncate,omitempty"`
}

type embeddingResponse struct {
	Data []struct {
		Embedding []float32 `json:"embedding"`
		Index     int       `json:"index"`
	} `json:"data"`
	Error *apiError `json:"error"`
}

type apiError struct {
	Message string `json:"message"`
	Code    string `json:"code"`
}

// Embed returns one embedding vector per input string, in order.
func (c *Client) Embed(ctx context.Context, model string, inputs []string) ([][]float32, error) {
	if len(inputs) == 0 {
		return nil, fmt.Errorf("embed: empty input")
	}

	var out [][]float32
	// Batch in small groups to keep request size manageable for local models.
	const batchSize = 8
	for i := 0; i < len(inputs); i += batchSize {
		end := i + batchSize
		if end > len(inputs) {
			end = len(inputs)
		}
		batch := inputs[i:end]

		body, err := c.postJSON(ctx, "/v1/embeddings", embeddingRequest{
			Model:    model,
			Input:    batch,
			Truncate: true,
		})
		if err != nil {
			return nil, err
		}

		var resp embeddingResponse
		if err := json.Unmarshal(body, &resp); err != nil {
			return nil, fmt.Errorf("embed decode: %w", err)
		}
		if resp.Error != nil {
			return nil, fmt.Errorf("embed api: %s (%s)", resp.Error.Message, resp.Error.Code)
		}
		if len(resp.Data) != len(batch) {
			return nil, fmt.Errorf("embed: expected %d vectors, got %d", len(batch), len(resp.Data))
		}
		// Order by Index so batch results stay aligned with inputs.
		ordered := make([][]float32, len(batch))
		for _, d := range resp.Data {
			if d.Index < 0 || d.Index >= len(batch) {
				return nil, fmt.Errorf("embed: out-of-range index %d", d.Index)
			}
			if len(d.Embedding) == 0 {
				return nil, fmt.Errorf("embed: empty vector at index %d", d.Index)
			}
			ordered[d.Index] = d.Embedding
		}
		out = append(out, ordered...)
	}
	return out, nil
}

// ChatMessage is one turn in a chat completion request.
type ChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type chatRequest struct {
	Model       string        `json:"model"`
	Messages    []ChatMessage `json:"messages"`
	Temperature float64       `json:"temperature,omitempty"`
	MaxTokens   int           `json:"max_tokens,omitempty"`
}

type chatResponse struct {
	Choices []struct {
		Message ChatMessage `json:"message"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		TotalTokens      int `json:"total_tokens"`
	} `json:"usage"`
	Error *apiError `json:"error"`
}

// ChatResult is a non-streaming chat completion.
type ChatResult struct {
	Content          string
	PromptTokens     int
	CompletionTokens int
	TotalTokens      int
}

// ChatCompletion runs a non-streaming chat completion.
func (c *Client) ChatCompletion(ctx context.Context, model string, messages []ChatMessage) (ChatResult, error) {
	body, err := c.postJSON(ctx, "/v1/chat/completions", chatRequest{
		Model:       model,
		Messages:    messages,
		Temperature: 0.2,
		MaxTokens:   1024,
	})
	if err != nil {
		return ChatResult{}, err
	}

	var resp chatResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return ChatResult{}, fmt.Errorf("chat decode: %w", err)
	}
	if resp.Error != nil {
		return ChatResult{}, fmt.Errorf("chat api: %s (%s)", resp.Error.Message, resp.Error.Code)
	}
	if len(resp.Choices) == 0 {
		return ChatResult{}, fmt.Errorf("chat: empty choices")
	}

	result := ChatResult{Content: resp.Choices[0].Message.Content}
	if resp.Usage != nil {
		result.PromptTokens = resp.Usage.PromptTokens
		result.CompletionTokens = resp.Usage.CompletionTokens
		result.TotalTokens = resp.Usage.TotalTokens
	}
	return result, nil
}

type rerankRequest struct {
	Model           string   `json:"model"`
	Query           string   `json:"query"`
	Documents       []string `json:"documents"`
	TopN            int      `json:"top_n,omitempty"`
	ReturnDocuments bool     `json:"return_documents"`
}

type rerankResponse struct {
	Data []struct {
		Index          int     `json:"index"`
		RelevanceScore float64 `json:"relevance_score"`
		Document       string  `json:"document,omitempty"`
	} `json:"data"`
	Error *apiError `json:"error"`
}

// RerankHit is one document after Kronk /v1/rerank.
type RerankHit struct {
	Index          int
	RelevanceScore float64
}

// Rerank scores documents against a query. documents[i] maps to Index i in the request.
func (c *Client) Rerank(ctx context.Context, model, query string, documents []string, topN int) ([]RerankHit, error) {
	if len(documents) == 0 {
		return nil, nil
	}
	if topN <= 0 || topN > len(documents) {
		topN = len(documents)
	}

	body, err := c.postJSON(ctx, "/v1/rerank", rerankRequest{
		Model:           model,
		Query:           query,
		Documents:       documents,
		TopN:            topN,
		ReturnDocuments: false,
	})
	if err != nil {
		return nil, err
	}

	var resp rerankResponse
	if err := json.Unmarshal(body, &resp); err != nil {
		return nil, fmt.Errorf("rerank decode: %w", err)
	}
	if resp.Error != nil {
		return nil, fmt.Errorf("rerank api: %s (%s)", resp.Error.Message, resp.Error.Code)
	}

	out := make([]RerankHit, 0, len(resp.Data))
	for _, d := range resp.Data {
		out = append(out, RerankHit{Index: d.Index, RelevanceScore: d.RelevanceScore})
	}
	return out, nil
}

// Kronk application errors sometimes use top-level code/message instead of OpenAI error envelopes.
type kronkAppError struct {
	Code    string `json:"code"`
	Message string `json:"message"`
}

func (c *Client) postJSON(ctx context.Context, path string, payload any) ([]byte, error) {
	raw, err := json.Marshal(payload)
	if err != nil {
		return nil, fmt.Errorf("marshal: %w", err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.baseURL+path, bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.token != "" {
		req.Header.Set("Authorization", "Bearer "+c.token)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("http %s: %w", path, err)
	}
	defer func() { _ = resp.Body.Close() }()

	body, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		var appErr kronkAppError
		if json.Unmarshal(body, &appErr) == nil && appErr.Message != "" {
			return nil, fmt.Errorf("%s: status %d: %s (%s)", path, resp.StatusCode, appErr.Message, appErr.Code)
		}
		return nil, fmt.Errorf("%s: status %d: %s", path, resp.StatusCode, truncate(string(body), 400))
	}
	return body, nil
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}
