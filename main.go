package main

import (
	"database/sql"
	"fmt"
	"log"
	"net/http"
	"os"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
)

var db *sql.DB

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	if dsn := os.Getenv("DATABASE_URL"); dsn != "" {
		var err error
		db, err = sql.Open("pgx", dsn)
		if err != nil {
			log.Printf("db open: %v", err)
		} else {
			db.SetConnMaxLifetime(5 * time.Minute)
			// Retry in the background — CNPG may still be creating the database.
			go retryInitSchema()
		}
	}

	http.HandleFunc("/", homeHandler)
	http.HandleFunc("/env", envHandler)
	http.HandleFunc("/db", dbHandler)
	log.Fatal(http.ListenAndServe(":"+port, nil))
}

func retryInitSchema() {
	for {
		if err := initSchema(); err != nil {
			log.Printf("db schema init (will retry): %v", err)
			time.Sleep(5 * time.Second)
			continue
		}
		log.Println("db schema ready")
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
//   GET /db          — list stored messages (newest first)
//   GET /db?msg=foo  — store a message and confirm
func dbHandler(w http.ResponseWriter, r *http.Request) {
	if db == nil {
		http.Error(w, `DATABASE_URL not set — redeploy with "database": true`, http.StatusServiceUnavailable)
		return
	}

	if msg := r.URL.Query().Get("msg"); msg != "" {
		if _, err := db.ExecContext(r.Context(), "INSERT INTO messages (body) VALUES ($1)", msg); err != nil {
			http.Error(w, "insert: "+err.Error(), http.StatusInternalServerError)
			return
		}
		fmt.Fprintln(w, "stored: "+msg)
		return
	}

	rows, err := db.QueryContext(r.Context(),
		"SELECT id, body, ts FROM messages ORDER BY id DESC LIMIT 20")
	if err != nil {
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
