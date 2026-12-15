package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"
)

func TestReadinessDoesNotStopApplication(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "unready")
	t.Setenv("READINESS_FILE", marker)
	h := handler(marker, "inventory-first", "uid-first")
	check := func(path string, want int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		h.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", path, w.Code, want)
		}
		return w
	}
	check("/readyz", http.StatusOK)
	if err := setReady([]string{"-value=false"}); err != nil {
		t.Fatal(err)
	}
	check("/readyz", http.StatusServiceUnavailable)
	check("/livez", http.StatusOK)
	w := check("/inventory", http.StatusOK)
	var got inventory
	if err := json.NewDecoder(w.Body).Decode(&got); err != nil {
		t.Fatal(err)
	}
	if got.Pod != "inventory-first" || got.UID != "uid-first" || got.Stock != 10 || got.Requests != 1 {
		t.Fatalf("unexpected inventory: %+v", got)
	}
	if err := setReady([]string{"-value=true"}); err != nil {
		t.Fatal(err)
	}
	check("/readyz", http.StatusOK)
}

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestClientUsesServiceNameAndContinuesAfterFailures(t *testing.T) {
	requests := 0
	h := handler(filepath.Join(t.TempDir(), "unready"), "replica", "uid")
	transport := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		if r.URL.Host != "inventory:8080" || r.URL.Path != "/inventory" {
			t.Fatalf("unexpected URL: %s", r.URL)
		}
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w.Result(), nil
	})
	if err := clientWithHTTP([]string{"-count", "2", "-interval", "0s"}, &http.Client{Transport: transport}); err != nil {
		t.Fatal(err)
	}
	if requests != 2 {
		t.Fatalf("expected two requests, got %d", requests)
	}
	requests = 0
	failing := roundTripFunc(func(r *http.Request) (*http.Response, error) {
		requests++
		w := httptest.NewRecorder()
		if requests == 1 {
			http.Error(w, "unavailable", http.StatusServiceUnavailable)
		} else {
			h.ServeHTTP(w, r)
		}
		return w.Result(), nil
	})
	if err := clientWithHTTP([]string{"-count", "2", "-interval", "0s"}, &http.Client{Transport: failing}); err == nil {
		t.Fatal("client must report failed requests")
	}
	if requests != 2 {
		t.Fatalf("client stopped after a failure: got %d requests", requests)
	}
}
