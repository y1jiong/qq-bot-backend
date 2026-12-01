package utility

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestWebhookFlightKey(t *testing.T) {
	key := func(header, method, url string, payload ...any) string {
		t.Helper()
		k, ok := webhookFlightKey(header, method, url, payload...)
		if !ok {
			t.Fatal("expected shareable request")
		}
		return k
	}
	base := key("Authorization: alice", http.MethodGet, "https://example.test/hook")
	if got := key("Authorization: alice", http.MethodGet, "https://example.test/hook"); got != base {
		t.Fatal("identical inputs must share a key")
	}
	for name, other := range map[string]string{
		"header": key("Authorization: bob", http.MethodGet, "https://example.test/hook"),
		"method": key("Authorization: alice", http.MethodHead, "https://example.test/hook"),
		"url":    key("Authorization: alice", http.MethodGet, "https://example.test/other"),
	} {
		if other == base {
			t.Errorf("%s was not included in the key", name)
		}
	}
	if key("c", "GET", "a|b") == key("b|c", "GET", "a") {
		t.Error("key fields are not unambiguously framed")
	}
	if _, ok := webhookFlightKey("", "POST", "u"); ok {
		t.Error("side-effecting requests must not be coalesced")
	}
	if key("", "GET", "u", "user=alice") != key("", "GET", "u", "user=alice") {
		t.Error("identical payloads must share a key")
	}
	if key("", "GET", "u", "user=alice") == key("", "GET", "u", "user=bob") {
		t.Error("different payloads share a key")
	}
	if key("", "GET", "u") == key("", "GET", "u", "user=alice") {
		t.Error("payload must be included in the key")
	}
	if key("", "GET", "u", []byte{0xff}) == key("", "GET", "u", []byte{0xfe}) {
		t.Error("binary payloads must be encoded losslessly")
	}
	if key("", "GET", "u", "abc") == key("", "GET", "u", []byte("abc")) {
		t.Error("payload types must remain distinct")
	}
	if _, ok := webhookFlightKey("", "GET", "u", map[string]any{"user": "alice"}); ok {
		t.Error("complex payloads must bypass coalescing")
	}
	if _, ok := webhookFlightKey("", "HEAD", "u", "file=@file:/tmp/file"); ok {
		t.Error("potential file uploads must bypass coalescing")
	}
}

func TestSendWebhookRequestCoalescesIdenticalCalls(t *testing.T) {
	for _, method := range []string{http.MethodGet, http.MethodHead} {
		t.Run(method, func(t *testing.T) {
			var requests atomic.Int32
			entered := make(chan struct{}, 32)
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				requests.Add(1)
				entered <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				w.Header().Set("Content-Type", "text/plain")
				if r.Method != http.MethodHead {
					_, _ = fmt.Fprint(w, "shared response")
				}
			}))
			defer server.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			const callers = 32
			type result struct {
				status int
				body   []byte
				err    error
			}
			results := make(chan result, callers)
			start := make(chan struct{})
			var ready sync.WaitGroup
			ready.Add(callers)
			for range callers {
				go func() {
					ready.Done()
					<-start
					status, _, body, err := SendWebhookRequest(ctx, "Authorization: same-user", method, server.URL)
					results <- result{status, body, err}
				}()
			}
			ready.Wait()
			close(start)
			select {
			case <-entered:
			case <-ctx.Done():
				close(release)
				t.Fatal("webhook did not reach server")
			}
			// Keep the response in flight while the remaining callers join it.
			timer := time.NewTimer(150 * time.Millisecond)
			select {
			case <-timer.C:
			case <-ctx.Done():
			}
			timer.Stop()
			close(release)
			bodies := make([][]byte, 0, callers)
			for range callers {
				select {
				case got := <-results:
					want := "shared response"
					if method == http.MethodHead {
						want = ""
					}
					if got.err != nil || got.status != http.StatusOK || string(got.body) != want {
						t.Fatalf("unexpected response: %#v", got)
					}
					bodies = append(bodies, got.body)
				case <-ctx.Done():
					t.Fatal("webhook callers did not finish")
				}
			}
			if n := requests.Load(); n != 1 {
				t.Fatalf("remote received %d requests for %d overlapping identical calls, want 1", n, callers)
			}
			if method == http.MethodGet {
				bodies[0][0] = 'X'
				for _, body := range bodies[1:] {
					if string(body) != "shared response" {
						t.Fatal("callers share a mutable response buffer")
					}
				}
			}
		})
	}
}

func TestSendWebhookRequestWaitingCallerCanCancel(t *testing.T) {
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests.Add(1)
		entered <- struct{}{}
		select {
		case <-release:
		case <-r.Context().Done():
			return
		}
		_, _ = fmt.Fprint(w, "ok")
	}))
	defer server.Close()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, body, err := SendWebhookRequest(ctx, "", http.MethodGet, server.URL)
		if err == nil && string(body) != "ok" {
			err = fmt.Errorf("unexpected body: %q", body)
		}
		done <- err
	}()
	select {
	case <-entered:
	case <-ctx.Done():
		close(release)
		t.Fatal("first request did not reach server")
	}
	waitCtx, stopWaiting := context.WithTimeout(ctx, 100*time.Millisecond)
	defer stopWaiting()
	_, _, _, err := SendWebhookRequest(waitCtx, "", http.MethodGet, server.URL)
	close(release)
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("waiting caller error = %v, want its own deadline exceeded", err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("canceling a waiter affected the first request: %v", err)
		}
	case <-ctx.Done():
		t.Fatal("first request did not complete")
	}
	if n := requests.Load(); n != 1 {
		t.Errorf("remote received %d requests, want 1", n)
	}
}
