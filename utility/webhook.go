package utility

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"fmt"
	"net/http"
	"qq-bot-backend/internal/consts"
	"runtime"
	"sync"
	"time"

	"github.com/gogf/gf/v2/net/gclient"
	"golang.org/x/sync/semaphore"
	"golang.org/x/sync/singleflight"
)

var (
	sem   *semaphore.Weighted
	group singleflight.Group

	initSem = sync.OnceFunc(func() {
		// A maximum of runtime.NumCPU() concurrent requests can be made
		sem = semaphore.NewWeighted(int64(runtime.NumCPU()))
	})
)

type webhookResponse struct {
	statusCode  int
	contentType string
	body        []byte
}

// webhookFlightKey coalesces read requests with identical inputs. Keep both the
// complete raw header and payload in the key, including for future read methods
// with request bodies. Complex payloads are not coalesced: their JSON encoding
// need not match what gclient sends over the wire.
func webhookFlightKey(header, method, url string, payload ...any) (string, bool) {
	if method != http.MethodGet && method != http.MethodHead {
		return "", false
	}
	// gclient may interpret a HEAD payload as a multipart file upload. Identical
	// input strings then need not describe identical file contents.
	if method == http.MethodHead && len(payload) != 0 {
		return "", false
	}
	parts := []string{method, url, header}
	for _, value := range payload {
		switch v := value.(type) {
		case nil:
			parts = append(parts, "nil")
		case string:
			parts = append(parts, "string", v)
		case []byte:
			parts = append(parts, "bytes", string(v))
		default:
			return "", false
		}
	}
	// Length-prefix every field so arbitrary bytes and delimiters stay distinct.
	// Hashing bounds the key size and avoids retaining raw credentials in the map.
	hash := sha256.New()
	for _, part := range parts {
		var length [8]byte
		binary.BigEndian.PutUint64(length[:], uint64(len(part)))
		hash.Write(length[:])
		hash.Write([]byte(part))
	}
	return string(hash.Sum(nil)), true
}

func SendWebhookRequest(ctx context.Context, header, method, url string, payload ...any,
) (statusCode int, contentType string, body []byte, err error) {
	if err := ctx.Err(); err != nil {
		return 0, "", nil, err
	}
	initSem()

	request := func() (any, error) {
		// Acquire inside singleflight so duplicate callers do not use permits.
		const cost = 1
		if err := sem.Acquire(ctx, cost); err != nil {
			return nil, fmt.Errorf("failed to acquire semaphore: %w", err)
		}
		defer sem.Release(cost)

		c := gclient.New().SetTimeout(30 * time.Second).SetAgent(consts.ProjName + "/" + consts.Version)
		if header != "" {
			c.SetHeaderRaw(header)
		}
		resp, err := c.DoRequest(ctx, method, url, payload...)
		if err != nil {
			return nil, fmt.Errorf("request failed: %w", err)
		}
		if resp == nil {
			return nil, fmt.Errorf("request failed: empty response")
		}
		defer resp.Close()
		return &webhookResponse{resp.StatusCode, resp.Header.Get("Content-Type"), resp.ReadAll()}, nil
	}

	var value any
	if key, share := webhookFlightKey(header, method, url, payload...); share {
		// A waiting caller can cancel without waiting for another caller's I/O.
		select {
		case <-ctx.Done():
			return 0, "", nil, ctx.Err()
		case result := <-group.DoChan(key, request):
			value, err = result.Val, result.Err
		}
	} else {
		value, err = request()
	}
	if err != nil {
		return 0, "", nil, err
	}
	response := value.(*webhookResponse)
	// Callers may mutate body; singleflight's shared result must stay immutable.
	return response.statusCode, response.contentType, bytes.Clone(response.body), nil
}
