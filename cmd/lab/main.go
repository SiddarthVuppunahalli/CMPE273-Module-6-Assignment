package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"sync/atomic"
	"syscall"
	"time"
)

type inventory struct {
	Pod      string `json:"pod"`
	UID      string `json:"uid"`
	Stock    int    `json:"stock"`
	Requests uint64 `json:"requests"`
}

func readinessFile() string {
	if path := os.Getenv("READINESS_FILE"); path != "" {
		return path
	}
	return "/state/unready"
}

func handler(marker, pod, uid string) http.Handler {
	mux := http.NewServeMux()
	var requests atomic.Uint64
	mux.HandleFunc("GET /inventory", func(w http.ResponseWriter, r *http.Request) {
		response := inventory{Pod: pod, UID: uid, Stock: 10, Requests: requests.Add(1)}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		_ = json.NewEncoder(w).Encode(response)
		log.Printf("inventory pod=%s request=%d remote=%s", pod, response.Requests, r.RemoteAddr)
	})
	mux.HandleFunc("GET /readyz", func(w http.ResponseWriter, r *http.Request) {
		if _, err := os.Stat(marker); !errors.Is(err, os.ErrNotExist) {
			http.Error(w, "not ready", http.StatusServiceUnavailable)
			return
		}
		fmt.Fprintln(w, "ready")
	})
	mux.HandleFunc("GET /livez", func(w http.ResponseWriter, r *http.Request) {
		fmt.Fprintln(w, "alive")
	})
	return mux
}

func serve(args []string) error {
	flags := flag.NewFlagSet("serve", flag.ContinueOnError)
	addr := flags.String("addr", ":8080", "HTTP listen address")
	if err := flags.Parse(args); err != nil {
		return err
	}
	pod := os.Getenv("POD_NAME")
	if pod == "" {
		pod, _ = os.Hostname()
	}
	server := &http.Server{Addr: *addr, Handler: handler(readinessFile(), pod, os.Getenv("POD_UID")), ReadHeaderTimeout: 5 * time.Second}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	go func() {
		<-ctx.Done()
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = server.Shutdown(shutdownCtx)
	}()
	log.Printf("listening address=%s pod=%s", *addr, pod)
	if err := server.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func setReady(args []string) error {
	flags := flag.NewFlagSet("ready", flag.ContinueOnError)
	value := flags.Bool("value", true, "whether this Pod should be ready")
	if err := flags.Parse(args); err != nil {
		return err
	}
	marker := readinessFile()
	if *value {
		if err := os.Remove(marker); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	} else {
		if err := os.MkdirAll(filepath.Dir(marker), 0755); err != nil {
			return err
		}
		if err := os.WriteFile(marker, []byte("maintenance\n"), 0644); err != nil {
			return err
		}
	}
	fmt.Printf("readiness=%t (Kubernetes updates Service routing after the next probe)\n", *value)
	return nil
}

func client(args []string) error {
	// Service routing is normally per connection. A new connection per request
	// makes both replicas observable instead of reusing one backend connection.
	transport := &http.Transport{DisableKeepAlives: true, Proxy: http.ProxyFromEnvironment}
	defer transport.CloseIdleConnections()
	return clientWithHTTP(args, &http.Client{Timeout: 3 * time.Second, Transport: transport})
}

func clientWithHTTP(args []string, httpClient *http.Client) error {
	flags := flag.NewFlagSet("client", flag.ContinueOnError)
	url := flags.String("url", "http://inventory:8080/inventory", "Inventory URL")
	count := flags.Int("count", 0, "number of requests; 0 means continuous")
	interval := flags.Duration("interval", 500*time.Millisecond, "delay between requests")
	if err := flags.Parse(args); err != nil {
		return err
	}
	if *count < 0 || *interval < 0 {
		return errors.New("count and interval must not be negative")
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	enc := json.NewEncoder(os.Stdout)
	failures := 0
	for sequence := 1; *count == 0 || sequence <= *count; sequence++ {
		if ctx.Err() != nil {
			break
		}
		entry := map[string]any{"time": time.Now().UTC().Format(time.RFC3339Nano), "sequence": sequence, "url": *url}
		request, err := http.NewRequestWithContext(ctx, http.MethodGet, *url, nil)
		var response inventory
		if err == nil {
			var res *http.Response
			res, err = httpClient.Do(request)
			if err == nil {
				entry["status"] = res.StatusCode
				if res.StatusCode != http.StatusOK {
					err = fmt.Errorf("HTTP status %d", res.StatusCode)
				} else {
					err = json.NewDecoder(res.Body).Decode(&response)
					if err == nil && response.Pod == "" {
						err = errors.New("response missing Pod identity")
					}
				}
				_ = res.Body.Close()
			}
		}
		if err != nil {
			entry["error"] = err.Error()
			failures++
		} else {
			entry["pod"], entry["uid"], entry["stock"], entry["requests"] = response.Pod, response.UID, response.Stock, response.Requests
		}
		if err := enc.Encode(entry); err != nil {
			return err
		}
		if *count != 0 && sequence == *count {
			break
		}
		timer := time.NewTimer(*interval)
		select {
		case <-ctx.Done():
			timer.Stop()
		case <-timer.C:
		}
	}
	if failures > 0 {
		return fmt.Errorf("%d requests failed; see JSON logs", failures)
	}
	return nil
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New("usage: lab serve|client|ready [flags]")
	}
	switch args[0] {
	case "serve":
		return serve(args[1:])
	case "client":
		return client(args[1:])
	case "ready":
		return setReady(args[1:])
	default:
		return fmt.Errorf("unknown command %q", args[0])
	}
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		log.Print(err)
		os.Exit(1)
	}
}
