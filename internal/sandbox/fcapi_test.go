package sandbox

import (
	"context"
	"encoding/json"
	"net"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFCClient(t *testing.T) {
	sock := filepath.Join(t.TempDir(), "api.sock")
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second) // an upper bound, not a target
	defer cancel()
	c := newFCClient(sock)
	// The socket does not exist yet; waitReady must keep polling.
	got := make(chan map[string]any, 1)
	go func() {
		time.Sleep(20 * time.Millisecond)
		l, err := net.Listen("unix", sock)
		if err != nil {
			t.Error(err)
			return
		}
		_ = http.Serve(l, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			switch r.URL.Path {
			case "/":
				w.WriteHeader(http.StatusOK)
			case "/actions":
				var m map[string]any
				_ = json.NewDecoder(r.Body).Decode(&m)
				got <- m
				w.WriteHeader(http.StatusNoContent)
			default:
				http.Error(w, `{"fault_message":"bad"}`, http.StatusBadRequest)
			}
		}))
	}()
	if err := c.waitReady(ctx); err != nil {
		t.Fatal(err)
	}
	if err := c.call(ctx, http.MethodPut, "/actions", map[string]any{"action_type": "InstanceStart"}); err != nil {
		t.Fatal(err)
	}
	if m := <-got; m["action_type"] != "InstanceStart" {
		t.Fatalf("body %v", m)
	}
	err := c.call(ctx, http.MethodPut, "/drives/x", map[string]any{})
	if err == nil || !strings.Contains(err.Error(), "fault_message") {
		t.Fatalf("want API error with body, got %v", err)
	}
}

func TestBootArgs(t *testing.T) {
	if a := BootArgs("python"); !strings.HasSuffix(a, "init=/sbin/sb-init sb.workload=python") {
		t.Fatal(a)
	}
}
