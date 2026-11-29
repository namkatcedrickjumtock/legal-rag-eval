// Package rag builds grounded prompts and runs retrieve-then-generate with optional rerank.
package rag

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/kronk"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/store"
)

const systemPrompt = `You are Itamba's legal research assistant for a RAG proof-of-concept.
Answer ONLY using the Context passages below.
- Cite source_ref values for claims you make.
- If the Context does not support an answer, say you do not know based on the available library excerpts.
- Do not invent statutes, article numbers, or holdings that are not in the Context.
- Prefer concise, readable answers suitable for an AI Overview panel.`

// Timings holds per-stage latency for POC measurements.
type Timings struct {
	EmbedMS    int64 `json:"embed_ms"`
	RetrieveMS int64 `json:"retrieve_ms"`
	RerankMS   int64 `json:"rerank_ms"`
	GenerateMS int64 `json:"generate_ms"`
	TotalMS    int64 `json:"total_ms"`
}

// Answer is a grounded chat response with citations and timings.
type Answer struct {
	Text       string        `json:"text"`
	Chunks     []store.Chunk `json:"chunks"`
	Timings    Timings       `json:"timings"`
	PromptTok  int           `json:"prompt_tokens"`
	Completion int           `json:"completion_tokens"`
}

// Pipeline retrieves context (embed → pgvector → optional rerank) then calls Kronk chat.
type Pipeline struct {
	Kronk       *kronk.Client
	Store       *store.Store
	EmbedModel  string
	ChatModel   string
	RerankModel string
	// CandidateK is how many vector hits to fetch before rerank.
	CandidateK int
	// TopK is how many passages to keep after rerank (or after vector search if no rerank).
	TopK int
}

// Ask embeds the question, retrieves + reranks chunks, and generates a grounded answer.
func (p *Pipeline) Ask(ctx context.Context, question string, filters store.RetrieveFilters) (Answer, error) {
	return p.AskWithHistory(ctx, question, nil, filters)
}

// AskWithHistory runs retrieval for the latest question and generates with prior turns.
// history is prior user/assistant messages (not including the new question).
func (p *Pipeline) AskWithHistory(ctx context.Context, question string, history []kronk.ChatMessage, filters store.RetrieveFilters) (Answer, error) {
	start := time.Now()
	var a Answer

	t0 := time.Now()
	vecs, err := p.Kronk.Embed(ctx, p.EmbedModel, []string{question})
	if err != nil {
		return a, fmt.Errorf("embed query: %w", err)
	}
	a.Timings.EmbedMS = time.Since(t0).Milliseconds()

	candidateK := p.CandidateK
	if candidateK <= 0 {
		candidateK = 12
	}
	topK := p.TopK
	if topK <= 0 {
		topK = 5
	}

	t1 := time.Now()
	chunks, err := p.Store.SearchCosine(ctx, vecs[0], candidateK, filters)
	if err != nil {
		return a, fmt.Errorf("retrieve: %w", err)
	}
	a.Timings.RetrieveMS = time.Since(t1).Milliseconds()

	if p.RerankModel != "" && len(chunks) > 0 {
		tR := time.Now()
		docs := make([]string, len(chunks))
		for i, c := range chunks {
			docs[i] = c.Title + "\n" + c.Body
		}
		hits, err := p.Kronk.Rerank(ctx, p.RerankModel, question, docs, topK)
		if err != nil {
			return a, fmt.Errorf("rerank: %w", err)
		}
		a.Timings.RerankMS = time.Since(tR).Milliseconds()

		reranked := make([]store.Chunk, 0, len(hits))
		for _, h := range hits {
			if h.Index < 0 || h.Index >= len(chunks) {
				continue
			}
			c := chunks[h.Index]
			c.Score = h.RelevanceScore
			reranked = append(reranked, c)
		}
		chunks = reranked
	} else if len(chunks) > topK {
		chunks = chunks[:topK]
	}
	a.Chunks = chunks

	userMsg := buildUserMessage(chunks, question)
	messages := []kronk.ChatMessage{{Role: "system", Content: systemPrompt}}
	messages = append(messages, history...)
	messages = append(messages, kronk.ChatMessage{Role: "user", Content: userMsg})

	t2 := time.Now()
	chat, err := p.Kronk.ChatCompletion(ctx, p.ChatModel, messages)
	if err != nil {
		return a, fmt.Errorf("generate: %w", err)
	}
	a.Timings.GenerateMS = time.Since(t2).Milliseconds()
	a.Timings.TotalMS = time.Since(start).Milliseconds()
	a.Text = chat.Content
	a.PromptTok = chat.PromptTokens
	a.Completion = chat.CompletionTokens
	return a, nil
}

func buildUserMessage(chunks []store.Chunk, question string) string {
	var b strings.Builder
	b.WriteString("Context:\n\n")
	if len(chunks) == 0 {
		b.WriteString("(no passages retrieved)\n")
	}
	for i, c := range chunks {
		fmt.Fprintf(&b, "[%d] source_ref=%s\ntitle=%s\n%s\n\n", i+1, c.SourceRef, c.Title, c.Body)
	}
	b.WriteString("Question: ")
	b.WriteString(strings.TrimSpace(question))
	b.WriteString("\n")
	return b.String()
}
