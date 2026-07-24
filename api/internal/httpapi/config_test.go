package httpapi

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"cortex/api/internal/auth"
	"cortex/api/internal/store"
	"cortex/api/internal/types"
)

func TestConfigReportsSkipAuth(t *testing.T) {
	srv := New(store.New(), auth.NewMemory(nil, auth.WithSkipAuth(true)), nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("status %d", w.Code)
	}
	var cfg types.ServerConfig
	if err := json.Unmarshal(w.Body.Bytes(), &cfg); err != nil {
		t.Fatal(err)
	}
	if !cfg.SkipAuth {
		t.Fatal("config should report skipAuth=true")
	}
}

func TestConfigReachableWithoutSession(t *testing.T) {
	srv := New(store.New(), auth.NewMemory(nil), nil, nil)
	req := httptest.NewRequest(http.MethodGet, "/api/config", nil)
	w := httptest.NewRecorder()
	srv.ServeHTTP(w, req)
	if w.Code != http.StatusOK {
		t.Fatalf("config must be public, got %d", w.Code)
	}
	var cfg types.ServerConfig
	json.Unmarshal(w.Body.Bytes(), &cfg)
	if cfg.SkipAuth {
		t.Fatal("skipAuth should be false")
	}
}
