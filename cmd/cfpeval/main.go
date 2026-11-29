// Command cfpeval is a THROWAWAY measurement harness for the CFP (not part of the product).
// It runs a query set through the real RAG pipeline and prints JSON with per-stage timings,
// plus a vector-only (no rerank) retrieval baseline.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"time"

	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/config"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/kronk"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/rag"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/store"
)

type query struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	Note string `json:"note"`
}

type hit struct {
	SourceRef  string  `json:"source_ref"`
	DocumentID string  `json:"document_id"`
	MaterialID string  `json:"material_id"`
	Title      string  `json:"title"`
	Score      float64 `json:"score"`
	Snippet    string  `json:"snippet"`
}

type result struct {
	ID         string           `json:"id"`
	Text       string           `json:"text"`
	Note       string           `json:"note"`
	VectorOnly []hit            `json:"vector_only_top5"`
	VectorMS   map[string]int64 `json:"vector_only_ms"`
	Reranked   []hit            `json:"reranked_top5"`
	Answer     string           `json:"answer"`
	Timings    rag.Timings      `json:"timings"`
	PromptTok  int              `json:"prompt_tokens"`
	Completion int              `json:"completion_tokens"`
	Error      string           `json:"error,omitempty"`
}

func snip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func toHits(cs []store.Chunk) []hit {
	out := make([]hit, 0, len(cs))
	for _, c := range cs {
		out = append(out, hit{c.SourceRef, c.DocumentID, c.MaterialID, c.Title, c.Score, snip(c.Body, 220)})
	}
	return out
}

func main() {
	if len(os.Args) < 2 {
		fmt.Fprintln(os.Stderr, "usage: cfpeval queries.json")
		os.Exit(2)
	}
	raw, err := os.ReadFile(os.Args[1])
	must(err)
	var qs []query
	must(json.Unmarshal(raw, &qs))

	cfg, err := config.Load()
	must(err)
	ctx := context.Background()
	st, err := store.Connect(ctx, cfg.RagDB)
	must(err)
	defer st.Close()

	k := kronk.New(cfg.KronkBaseURL, cfg.KronkToken)
	pipe := &rag.Pipeline{Kronk: k, Store: st, EmbedModel: cfg.EmbedModel, ChatModel: cfg.ChatModel,
		RerankModel: cfg.RerankModel, CandidateK: cfg.CandidateK, TopK: cfg.TopK}

	// Cold start: first call loads models into memory. Report separately.
	t := time.Now()
	_, werr := pipe.Ask(ctx, "warmup", store.RetrieveFilters{})
	fmt.Fprintf(os.Stderr, "COLD first call (model load): %dms err=%v\n", time.Since(t).Milliseconds(), werr)

	var results []result
	for _, q := range qs {
		r := result{ID: q.ID, Text: q.Text, Note: q.Note}
		qctx, cancel := context.WithTimeout(ctx, 6*time.Minute)

		te := time.Now()
		vecs, err := k.Embed(qctx, cfg.EmbedModel, []string{q.Text})
		if err == nil {
			embedMS := time.Since(te).Milliseconds()
			tr := time.Now()
			vh, err2 := st.SearchCosine(qctx, vecs[0], 5, store.RetrieveFilters{})
			if err2 == nil {
				r.VectorOnly = toHits(vh)
				r.VectorMS = map[string]int64{"embed": embedMS, "retrieve": time.Since(tr).Milliseconds()}
			} else {
				err = err2
			}
		}
		if err != nil {
			r.Error = "vector-only: " + err.Error()
		}

		if os.Getenv("CFPEVAL_NOGEN") == "1" {
			// retrieval-only: vector top-12 then rerank to top-5, no generation
			var rerr error
			if err == nil {
				cands, e1 := st.SearchCosine(qctx, vecs[0], cfg.CandidateK, store.RetrieveFilters{})
				if e1 != nil {
					rerr = e1
				} else {
					docs := make([]string, len(cands))
					for i, c := range cands {
						docs[i] = c.Title + "\n" + c.Body
					}
					hs, e2 := k.Rerank(qctx, cfg.RerankModel, q.Text, docs, cfg.TopK)
					if e2 != nil {
						rerr = e2
					} else {
						var rr []store.Chunk
						for _, h := range hs {
							if h.Index >= 0 && h.Index < len(cands) {
								c := cands[h.Index]
								c.Score = h.RelevanceScore
								rr = append(rr, c)
							}
						}
						r.Reranked = toHits(rr)
					}
				}
			}
			cancel()
			if rerr != nil {
				r.Error += " rerank-path: " + rerr.Error()
			}
			results = append(results, r)
			continue
		}
		ans, err := pipe.Ask(qctx, q.Text, store.RetrieveFilters{})
		cancel()
		if err != nil {
			r.Error += " pipeline: " + err.Error()
		} else {
			r.Reranked = toHits(ans.Chunks)
			r.Answer = ans.Text
			r.Timings = ans.Timings
			r.PromptTok, r.Completion = ans.PromptTok, ans.Completion
		}
		fmt.Fprintf(os.Stderr, "done %s total=%dms\n", q.ID, r.Timings.TotalMS)
		results = append(results, r)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", "  ")
	must(enc.Encode(results))
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		os.Exit(1)
	}
}
