// Command chat is an interactive RAG REPL against Kronk + pgvector.
//
// Type a question, get a grounded answer with citations and latency timings.
// Type quit or exit to leave.
package main

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/config"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/kronk"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/rag"
	"github.com/namkatcedrickjumtock/legal-rag-eval/internal/store"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "ERROR: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg, err := config.Load()
	if err != nil {
		return err
	}

	ctx := context.Background()
	st, err := store.Connect(ctx, cfg.RagDB)
	if err != nil {
		return err
	}
	defer st.Close()

	n, err := st.Count(ctx)
	if err != nil {
		return err
	}
	if n == 0 {
		return fmt.Errorf("chunks table is empty — run rag/cmd/indexer after outbox events are relayed, or backfill via api/cmd/enqueue_search_outbox")
	}

	pipe := &rag.Pipeline{
		Kronk:      kronk.New(cfg.KronkBaseURL, cfg.KronkToken),
		Store:      st,
		EmbedModel: cfg.EmbedModel,
		ChatModel:  cfg.ChatModel,
		TopK:       cfg.TopK,
	}

	fmt.Printf("Itamba RAG POC chat (chunks=%d, top_k=%d)\n", n, cfg.TopK)
	fmt.Printf("embed=%s chat=%s kronk=%s\n", cfg.EmbedModel, cfg.ChatModel, cfg.KronkBaseURL)
	fmt.Println("Type a question (quit to exit).")

	sc := bufio.NewScanner(os.Stdin)
	for {
		fmt.Print("\nUSER> ")
		if !sc.Scan() {
			break
		}
		q := strings.TrimSpace(sc.Text())
		if q == "" {
			continue
		}
		if q == "quit" || q == "exit" {
			return nil
		}

		askCtx, cancel := context.WithTimeout(ctx, 5*time.Minute)
		ans, err := pipe.Ask(askCtx, q, store.RetrieveFilters{})
		cancel()
		if err != nil {
			fmt.Printf("ERROR: %v\n", err)
			continue
		}

		fmt.Println("\n--- Retrieved ---")
		for i, c := range ans.Chunks {
			fmt.Printf("%d. score=%.4f %s\n", i+1, c.Score, c.SourceRef)
		}
		fmt.Println("\nMODEL>")
		fmt.Println(ans.Text)
		fmt.Printf("\n[latency] embed=%dms retrieve=%dms generate=%dms total=%dms tokens(prompt=%d completion=%d)\n",
			ans.Timings.EmbedMS, ans.Timings.RetrieveMS, ans.Timings.GenerateMS, ans.Timings.TotalMS,
			ans.PromptTok, ans.Completion)
	}
	return sc.Err()
}
