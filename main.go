package main

import (
	"database/sql"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

var db *sql.DB

func main() {
	level := slog.LevelInfo
	if os.Getenv("LOG_LEVEL") == "debug" {
		level = slog.LevelDebug
	}
	logger := slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
	slog.SetDefault(logger)

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		var err error
		db, err = sql.Open("pgx", dsn)
		if err != nil {
			slog.Error("db open failed", "err", err)
		} else {
			db.SetConnMaxLifetime(5 * time.Minute)
			go retryInitSchema()
		}
	} else {
		slog.Info("no DATABASE_URL set, database disabled")
	}

	initStorage()

	mux := http.NewServeMux()
	mux.HandleFunc("/", homeHandler)
	mux.HandleFunc("/env", envHandler)
	mux.HandleFunc("/db", dbHandler)
	mux.HandleFunc("/storage", storageHandler)

	slog.Info("server starting", "port", port)
	if err := http.ListenAndServe(":"+port, logRequests(mux)); err != nil {
		slog.Error("server stopped", "err", err)
		os.Exit(1)
	}
}

// logRequests wraps each handler to emit a structured log line per request.
func logRequests(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		rw := &responseWriter{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(rw, r)
		slog.Info("request",
			"method", r.Method,
			"path", r.URL.Path,
			"status", rw.status,
			"duration_ms", time.Since(start).Milliseconds(),
			"remote", r.RemoteAddr,
		)
	})
}

type responseWriter struct {
	http.ResponseWriter
	status int
}

func (rw *responseWriter) WriteHeader(code int) {
	rw.status = code
	rw.ResponseWriter.WriteHeader(code)
}

func retryInitSchema() {
	for {
		if err := initSchema(); err != nil {
			slog.Warn("db schema init failed, retrying", "err", err)
			time.Sleep(5 * time.Second)
			continue
		}
		slog.Info("db schema ready")
		return
	}
}

func initSchema() error {
	_, err := db.Exec(`CREATE TABLE IF NOT EXISTS messages (
		id   SERIAL PRIMARY KEY,
		body TEXT        NOT NULL,
		ts   TIMESTAMPTZ NOT NULL DEFAULT NOW()
	)`)
	return err
}

func homeHandler(w http.ResponseWriter, r *http.Request) {
	greeting := os.Getenv("GREETING")
	if greeting == "" {
		greeting = "Hello from kloudrun!"
	}
	fmt.Fprintln(w, greeting)
}

func envHandler(w http.ResponseWriter, r *http.Request) {
	vars := []string{"GREETING", "APP_ENV", "LOG_LEVEL"}
	for _, k := range vars {
		if v := os.Getenv(k); v != "" {
			fmt.Fprintf(w, "%s=%s\n", k, v)
		}
	}
}

// dbHandler handles /db.
//
//	GET /db          — list stored messages (newest first)
//	GET /db?msg=foo  — store a message and confirm
func dbHandler(w http.ResponseWriter, r *http.Request) {
	if db == nil {
		http.Error(w, `DATABASE_URL not set — redeploy with "database": true`, http.StatusServiceUnavailable)
		return
	}

	if msg := r.URL.Query().Get("msg"); msg != "" {
		if _, err := db.ExecContext(r.Context(), "INSERT INTO messages (body) VALUES ($1)", msg); err != nil {
			slog.Error("db insert failed", "err", err)
			http.Error(w, "insert: "+err.Error(), http.StatusInternalServerError)
			return
		}
		slog.Debug("message stored", "body", msg)
		fmt.Fprintln(w, "stored: "+msg)
		return
	}

	rows, err := db.QueryContext(r.Context(),
		"SELECT id, body, ts FROM messages ORDER BY id DESC LIMIT 20")
	if err != nil {
		slog.Error("db query failed", "err", err)
		http.Error(w, "query: "+err.Error(), http.StatusInternalServerError)
		return
	}
	defer rows.Close()

	count := 0
	for rows.Next() {
		var id int
		var body string
		var ts time.Time
		if err := rows.Scan(&id, &body, &ts); err != nil {
			continue
		}
		fmt.Fprintf(w, "[%d] %s  (%s)\n", id, body, ts.UTC().Format("2006-01-02 15:04:05 UTC"))
		count++
	}
	if count == 0 {
		fmt.Fprintln(w, "(no messages yet — try /db?msg=hello)")
	}
}
