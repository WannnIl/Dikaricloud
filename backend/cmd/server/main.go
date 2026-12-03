package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"dikaricloud/backend/internal/config"
	"dikaricloud/backend/internal/server"
)

func main() {
	healthCheck := flag.Bool("healthcheck", false, "Run container HTTP health check and exit")
	flag.Parse()

	if *healthCheck {
		port := os.Getenv("PORT")
		if port == "" {
			port = "8080"
		}
		client := &http.Client{Timeout: 4 * time.Second}
		resp, err := client.Get(fmt.Sprintf("http://127.0.0.1:%s/api/v1/health", port))
		if err != nil || resp.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		_ = resp.Body.Close()
		os.Exit(0)
	}

	cfg, err := config.Load()
	if err != nil {
		log.Fatalf("[FATAL] Failed to load configuration: %v", err)
	}

	app, err := server.NewApp(cfg)
	if err != nil {
		log.Fatalf("[FATAL] Failed to initialize server: %v", err)
	}
	defer app.Close()

	addr := fmt.Sprintf("%s:%d", cfg.Host, cfg.Port)
	httpSrv := &http.Server{
		Addr:              addr,
		Handler:           app.Router(),
		MaxHeaderBytes:    1 << 20, // 1 MiB header limit
		ReadHeaderTimeout: 15 * time.Second,
		ReadTimeout:       5 * time.Minute,
		WriteTimeout:      0, // Per-chunk write deadlines enforced via http.ResponseController on long streams
		IdleTimeout:       120 * time.Second,
	}

	stopCh := make(chan os.Signal, 1)
	signal.Notify(stopCh, os.Interrupt, syscall.SIGTERM)

	go func() {
		log.Printf("[SERVER] Dikaricloud running on http://%s (env=%s, data=%s)", addr, cfg.AppEnv, cfg.DataDir)
		if err := httpSrv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Fatalf("[FATAL] HTTP server error: %v", err)
		}
	}()

	<-stopCh
	log.Println("[SERVER] Shutting down gracefully...")

	shutdownCtx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	if err := httpSrv.Shutdown(shutdownCtx); err != nil {
		log.Printf("[WARN] Graceful HTTP shutdown error: %v", err)
	}
	log.Println("[SERVER] Stopped cleanly.")
}
