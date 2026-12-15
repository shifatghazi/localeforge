package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// Client talks to any OpenAI-compatible API: xAI (Grok), OpenAI, or a
// local server such as Ollama (http://localhost:11434/v1).
type Client struct {
	BaseURL        string // e.g. https://api.x.ai/v1
	APIKey         string
	Model          string // chat model
	EmbeddingModel string // optional; used by Embed
	HTTP           *http.Client
}

func (c *Client) Name() string { return c.Model }

func (c *Client) httpClient() *http.Client {
	if c.HTTP != nil {
		return c.HTTP
	}
	return &http.Client{Timeout: 60 * time.Second}
}

func (c *Client) post(ctx context.Context, path string, body, out any) error {
	data, err := json.Marshal(body)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(data))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")
	if c.APIKey != "" {
		req.Header.Set("Authorization", "Bearer "+c.APIKey)
	}
	resp, err := c.httpClient().Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 4<<20))
	if err != nil {
		return err
	}
	if resp.StatusCode/100 != 2 {
		return fmt.Errorf("%s %s: %s: %s", http.MethodPost, path, resp.Status, truncate(string(raw), 300))
	}
	return json.Unmarshal(raw, out)
}

type chatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

// Translate implements Translator.
func (c *Client) Translate(ctx context.Context, r Request) (string, error) {
	system, user := BuildPrompt(r)
	body := map[string]any{
		"model":       c.Model,
		"temperature": 0.2,
		"messages":    []chatMessage{{"system", system}, {"user", user}},
	}
	var out struct {
		Choices []struct {
			Message chatMessage `json:"message"`
		} `json:"choices"`
	}
	if err := c.post(ctx, "/chat/completions", body, &out); err != nil {
		return "", err
	}
	if len(out.Choices) == 0 {
		return "", fmt.Errorf("model returned no choices")
	}
	return Clean(out.Choices[0].Message.Content), nil
}

// Embed implements tm.Embedder using the /embeddings endpoint. dims must
// match the pgvector column size.
func (c *Client) Embed(ctx context.Context, texts []string, dims int) ([][]float32, error) {
	body := map[string]any{"model": c.EmbeddingModel, "input": texts, "dimensions": dims}
	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := c.post(ctx, "/embeddings", body, &out); err != nil {
		return nil, err
	}
	if len(out.Data) != len(texts) {
		return nil, fmt.Errorf("embeddings: got %d vectors for %d inputs", len(out.Data), len(texts))
	}
	vecs := make([][]float32, len(out.Data))
	for i, d := range out.Data {
		vecs[i] = d.Embedding
	}
	return vecs, nil
}

// APIEmbedder adapts Client to tm.Embedder with a fixed dimension.
type APIEmbedder struct {
	Client *Client
	Dims   int
}

func (a APIEmbedder) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	return a.Client.Embed(ctx, texts, a.Dims)
}

func truncate(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}
