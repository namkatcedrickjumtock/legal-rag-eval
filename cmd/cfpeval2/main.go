// Command cfpeval2 is a THROWAWAY CFP measurement harness (not product code).
// It chunks and embeds ONE document (the Code Civil) IN MEMORY, merges those chunks with the
// existing pgvector index's candidates, reranks, and prints top-5 per question. No DB writes.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"sort"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/chunk"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/config"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/kronk"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/store"
)

type query struct{ ID, Text string }

type cand struct {
	Ref, Title, Body, Src string
	Score                 float64
}

func cos(a, b []float32) float64 {
	var d, na, nb float64
	for i := range a {
		d += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	return d / (math.Sqrt(na)*math.Sqrt(nb) + 1e-12)
}

func snip(s string, n int) string {
	r := []rune(s)
	if len(r) > n {
		return string(r[:n]) + "…"
	}
	return s
}

func main() {
	docID := os.Args[2]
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

	dsn := os.Getenv("SOURCE_DSN") // e.g. postgres://user:pass@127.0.0.1:5432/legal?sslmode=disable
	if dsn == "" {
		fmt.Fprintln(os.Stderr, "set SOURCE_DSN to the source database that holds documents and materials")
		os.Exit(2)
	}
	src, err := pgx.Connect(ctx, dsn)
	must(err)
	defer src.Close(ctx)
	var dref, dtitle string
	must(src.QueryRow(ctx, `select coalesce(ref,''), title from documents where id=$1`, docID).Scan(&dref, &dtitle))
	rows, err := src.Query(ctx, `select id::text, coalesce(ref,''), coalesce(title,''), material_type, coalesce(json_body::text,''), coalesce(body,'') from materials where document_id=$1 and status='validated' order by position`, docID)
	must(err)
	var chunks []chunk.Row
	for rows.Next() {
		var id, ref, title, mt, jb, lb string
		must(rows.Scan(&id, &ref, &title, &mt, &jb, &lb))
		rs, e := chunk.BuildRows(chunk.Input{DocumentID: docID, DocumentRef: dref, DocumentTitle: dtitle, MaterialID: id, MaterialRef: ref, MaterialTitle: title, MaterialType: mt, JSONBody: jb, LegacyBody: lb}, 0, 0)
		if e == nil {
			chunks = append(chunks, rs...)
		}
	}
	must(rows.Err())
	fmt.Fprintf(os.Stderr, "document %q: %d chunks to embed\n", dtitle, len(chunks))

	t0 := time.Now()
	vecs := make([][]float32, 0, len(chunks))
	for i := 0; i < len(chunks); i += 8 {
		j := i + 8
		if j > len(chunks) {
			j = len(chunks)
		}
		b := make([]string, 0, 8)
		for _, c := range chunks[i:j] {
			b = append(b, c.Body)
		}
		v, e := k.Embed(ctx, cfg.EmbedModel, b)
		must(e)
		vecs = append(vecs, v...)
		if (i/8)%50 == 0 {
			fmt.Fprintf(os.Stderr, "  embedded %d/%d (%.0fs)\n", j, len(chunks), time.Since(t0).Seconds())
		}
	}
	fmt.Fprintf(os.Stderr, "embedding done in %.0fs\n", time.Since(t0).Seconds())

	type out struct {
		ID, Text string
		Top5     []map[string]any
	}
	var results []out
	for _, q := range qs {
		qv, e := k.Embed(ctx, cfg.EmbedModel, []string{q.Text})
		must(e)
		var all []cand
		for i, c := range chunks {
			all = append(all, cand{c.SourceRef, c.Title, c.Body, "CODE-CIVIL(in-memory)", cos(qv[0], vecs[i])})
		}
		dbc, e := st.SearchCosine(ctx, qv[0], cfg.CandidateK, store.RetrieveFilters{})
		must(e)
		for _, c := range dbc {
			all = append(all, cand{c.SourceRef, c.Title, c.Body, "existing-index", c.Score})
		}
		sort.Slice(all, func(a, b int) bool { return all[a].Score > all[b].Score })
		if len(all) > cfg.CandidateK {
			all = all[:cfg.CandidateK]
		}
		docs := make([]string, len(all))
		nCC := 0
		for i, c := range all {
			docs[i] = c.Title + "\n" + c.Body
			if c.Src != "existing-index" {
				nCC++
			}
		}
		hs, e := k.Rerank(ctx, cfg.RerankModel, q.Text, docs, cfg.TopK)
		must(e)
		o := out{ID: q.ID, Text: q.Text}
		for _, h := range hs {
			c := all[h.Index]
			o.Top5 = append(o.Top5, map[string]any{"src": c.Src, "ref": c.Ref, "title": snip(c.Title, 60), "rerank": h.RelevanceScore, "snippet": snip(c.Body, 170), "cosine": c.Score, "cc_in_candidates": nCC})
		}
		results = append(results, o)
	}
	enc := json.NewEncoder(os.Stdout)
	enc.SetIndent("", " ")
	must(enc.Encode(results))
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		os.Exit(1)
	}
}
