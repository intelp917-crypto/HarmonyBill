package main

import (
	"flag"
	"log"
	"net/http"
	"os"
	"time"

	"harmonybill/internal/app"
)

var version = "1.0.0"

func main() {
	dataDir := flag.String("data-dir", envOr("HARMONY_DATA", "./data"), "data directory")
	addr := flag.String("addr", envOr("HARMONY_ADDR", "127.0.0.1:8080"), "listen address")
	webDir := flag.String("web-dir", os.Getenv("HARMONY_WEB_DIR"), "optional external frontend directory (development)")
	showVersion := flag.Bool("version", false, "print version")
	flag.Parse()

	if *showVersion {
		println("HarmonyBill " + version)
		return
	}

	a, err := app.New(*dataDir, *webDir, version)
	if err != nil {
		log.Fatalf("cannot start HarmonyBill: %v", err)
	}
	defer a.Close()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           a.Handler(),
		ReadHeaderTimeout: 10 * time.Second,
	}
	log.Printf("HarmonyBill %s listening on http://%s", version, *addr)
	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("server error: %v", err)
	}
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
