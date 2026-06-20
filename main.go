package main

import (
	"fmt"
	"net/http"
	"os"
)

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		greeting := os.Getenv("GREETING")
		if greeting == "" {
			greeting = "Hello from kloudrun!"
		}
		fmt.Fprintln(w, greeting)
	})

	http.HandleFunc("/env", func(w http.ResponseWriter, r *http.Request) {
		vars := []string{"GREETING", "APP_ENV", "LOG_LEVEL"}
		for _, k := range vars {
			v := os.Getenv(k)
			if v != "" {
				fmt.Fprintf(w, "%s=%s\n", k, v)
			}
		}
	})

	http.ListenAndServe(":"+port, nil)
}
