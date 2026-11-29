package config

import "fmt"

const (
	postgresSSLModeDisable = "sslmode=disable"
	postgresSSLModeRequire = "sslmode=require"
)

// RagDB holds itamba_rag Postgres connection settings (RAG_DB_* env vars).
// Same split-variable pattern as SEARCH_DB_* in search/ and DB_* in api/.
type RagDB struct {
	Port           int    `conf:"env:RAG_DB_PORT,required"`
	DisableTLS     bool   `conf:"env:RAG_DB_DISABLE_TLS,default:false"`
	User           string `conf:"env:RAG_DB_USER,mask,required"`
	Password       string `conf:"env:RAG_DB_PASSWORD,mask,required"`
	Host           string `conf:"env:RAG_DB_HOST,required"`
	Name           string `conf:"env:RAG_DB_NAME,required"`
	MigrationsPath string `conf:"env:RAG_DB_MIGRATIONS_PATH,required"`
}

// DSN returns a pgx-compatible keyword connection string (same shape as search/cmd/common).
func (d RagDB) DSN() string {
	sslMode := postgresSSLModeRequire
	if d.DisableTLS {
		sslMode = postgresSSLModeDisable
	}
	return fmt.Sprintf("host=%s port=%d user=%s password=%s dbname=%s %s",
		d.Host, d.Port, d.User, d.Password, d.Name, sslMode)
}
