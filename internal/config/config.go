// Package config loads RAG POC environment settings.
package config

import (
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/ardanlabs/conf/v3"
	"github.com/joho/godotenv"
)

// Config holds runtime settings for ingest, chat CLIs, and the gRPC server.
type Config struct {
	KronkBaseURL   string `conf:"env:KRONK_BASE_URL,default:http://127.0.0.1:11435"`
	KronkToken     string `conf:"env:KRONK_TOKEN"`
	EmbedModel     string `conf:"env:KRONK_EMBED_MODEL,default:ggml-org/embeddinggemma-300m-qat-Q8_0"`
	ChatModel      string `conf:"env:KRONK_CHAT_MODEL,default:unsloth/Qwen3-0.6B-Q8_0"`
	RerankModel    string `conf:"env:KRONK_RERANK_MODEL,default:gpustack/bge-reranker-v2-m3-Q8_0"`
	TopK           int    `conf:"env:TOP_K,default:5"`
	CandidateK     int    `conf:"env:CANDIDATE_K,default:12"`
	ListenPort     string `conf:"env:LISTEN_PORT,default:8091"`
	ListenAddr     string `conf:"env:LISTEN_ADDR,default:127.0.0.1:8091"`
	SearchHostPort string `conf:"env:SEARCH_HOST_PORT,default:127.0.0.1:9085"`
	CORSOrigins    string `conf:"env:CORS_ORIGINS,default:http://127.0.0.1:3001,http://localhost:3001"`

	RagDB RagDB
}

// CORSOriginList splits CORS_ORIGINS into trimmed non-empty entries.
func (c Config) CORSOriginList() []string {
	var out []string
	for _, o := range strings.Split(c.CORSOrigins, ",") {
		o = strings.TrimSpace(o)
		if o != "" {
			out = append(out, o)
		}
	}
	return out
}

// Load reads optional .env then environment variables via ardanlabs/conf (search/api pattern).
func Load() (Config, error) {
	if _, err := os.Stat(".env"); err == nil {
		_ = godotenv.Load()
	}

	var cfg Config
	help, err := conf.Parse("", &cfg)
	if err != nil {
		if errors.Is(err, conf.ErrHelpWanted) {
			fmt.Println(help)
			return cfg, nil
		}
		return cfg, fmt.Errorf("parse config: %w", err)
	}
	return cfg, nil
}
