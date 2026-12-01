package utility

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestSendWebhookRequestDoesNotShareIdentity(t *testing.T) {
	for _, methods := range [][2]string{
		{http.MethodGet, http.MethodGet},
		{http.MethodHead, http.MethodHead},
		{http.MethodGet, http.MethodHead},
	} {
		t.Run(methods[0]+"_"+methods[1], func(t *testing.T) {
			entered := make(chan struct{}, 2)
			release := make(chan struct{})
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				entered <- struct{}{}
				select {
				case <-release:
				case <-r.Context().Done():
					return
				}
				identity := r.Header.Get("X-User-Id") + "/" + r.Header.Get("X-Group-Id")
				w.Header().Set("Content-Type", "text/plain; identity="+identity)
				w.WriteHeader(http.StatusOK)
				if r.Method != http.MethodHead {
					_, _ = fmt.Fprint(w, identity)
				}
			}))
			defer server.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			type result struct {
				status      int
				contentType string
				body        []byte
				err         error
			}
			request := func(method, user, group string) <-chan result {
				done := make(chan result, 1)
				go func() {
					status, contentType, body, err := SendWebhookRequest(ctx,
						"X-User-Id: "+user+"\nX-Group-Id: "+group, method, server.URL)
					done <- result{status, contentType, body, err}
				}()
				return done
			}

			first := request(methods[0], "alice", "group-a")
			select {
			case <-entered:
			case <-ctx.Done():
				close(release)
				t.Fatal("first webhook did not reach server")
			}
			second := request(methods[1], "bob", "group-b")
			// Hold the first response open so same-URL calls overlap. On a
			// single-CPU host the semaphore may serialize them; allow it to
			// proceed after the overlap window and still check both identities.
			timer := time.NewTimer(200 * time.Millisecond)
			select {
			case <-entered:
			case <-timer.C:
			case <-ctx.Done():
			}
			timer.Stop()
			close(release)

			for i, done := range []<-chan result{first, second} {
				want := []string{"alice/group-a", "bob/group-b"}[i]
				select {
				case got := <-done:
					if got.err != nil {
						t.Errorf("request %d: %v", i, got.err)
						continue
					}
					if got.status != http.StatusOK || got.contentType != "text/plain; identity="+want {
						t.Errorf("request %d: status=%d, type=%q; want identity %q", i, got.status, got.contentType, want)
					}
					wantBody := want
					if methods[i] == http.MethodHead {
						wantBody = ""
					}
					if string(got.body) != wantBody {
						t.Errorf("request %d: body=%q, want %q", i, got.body, wantBody)
					}
				case <-ctx.Done():
					t.Fatalf("request %d did not complete: %v", i, ctx.Err())
				}
			}
		})
	}
}
