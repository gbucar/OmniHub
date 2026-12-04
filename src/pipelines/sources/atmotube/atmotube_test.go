package atmotube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

func TestExtractPROErrorsDoNotExposeCredential(t *testing.T) {
	const key = "test/credential+only"
	for _, tt := range []struct {
		name, want string
		transport  roundTripFunc
	}{
		{"transport", "request failed", func(req *http.Request) (*http.Response, error) {
			return nil, fmt.Errorf("transport failed for %s with key %s", req.URL, key)
		}},
		{"HTTP error", "HTTP 401", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 401, Status: "401 " + key, Body: http.NoBody}, nil
		}},
		{"malformed data", "invalid response", func(*http.Request) (*http.Response, error) {
			return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
				`{"data":{"items":[{"time":"` + key + `"}]}}`))}, nil
		}},
	} {
		t.Run(tt.name, func(t *testing.T) {
			_, err := Extract(context.Background(), &http.Client{Transport: tt.transport}, "aa:bb:cc:dd:ee:ff", key, time.Time{}, time.Time{})
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("expected %q error, got %v", tt.want, err)
			}
			if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), "api_key=") {
				t.Fatal("error exposed the credential or query string")
			}
		})
	}
}

func TestExtractPRODoesNotFollowRedirects(t *testing.T) {
	requests := 0
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		requests++
		if requests == 1 {
			return &http.Response{StatusCode: http.StatusFound, Body: http.NoBody,
				Header: http.Header{"Location": {"https://redirect.invalid/"}}}, nil
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(`{"status":200}`))}, nil
	})}

	_, err := Extract(t.Context(), client, "aa:bb:cc:dd:ee:ff", "test-only-key", time.Time{}, time.Time{})
	if requests != 1 || err == nil || !strings.Contains(err.Error(), "HTTP 302") {
		t.Fatalf("expected the original redirect response after one request, got %v after %d requests", err, requests)
	}
	if client.CheckRedirect != nil {
		t.Fatal("Extract mutated the shared HTTP client")
	}
}

type trackedPROBody struct{ closed bool }

func (*trackedPROBody) Read([]byte) (int, error) { return 0, io.EOF }
func (b *trackedPROBody) Close() error {
	b.closed = true
	return nil
}

func TestExtractPRORateLimit(t *testing.T) {
	for _, scenario := range []string{"recovers", "exhausted", "canceled"} {
		t.Run(scenario, func(t *testing.T) {
			synctest.Test(t, func(t *testing.T) {
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				const key, mac = "test+legacy/key", "aa:bb:cc:dd:ee:ff"
				start := time.Date(2026, 4, 1, 23, 0, 0, 0, time.FixedZone("local", -4*3600))
				end := start.AddDate(0, 0, 6)
				var attempts int
				var limitedBody *trackedPROBody
				started := time.Now()
				client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
					attempts++
					if attempts > 2 || (attempts > 1 && scenario == "canceled") {
						t.Fatal("unexpected extra request")
					}
					q := req.URL.Query()
					if req.Method != http.MethodGet || req.URL.Scheme != "https" || req.URL.Host != "api.atmotube.com" || req.URL.Path != "/api/v1/data" || len(q) != 4 ||
						q.Get("api_key") != key || q.Get("mac") != mac || q.Get("start_date") != "2026-04-01" || q.Get("end_date") != "2026-04-07" {
						t.Fatal("legacy request contract changed")
					}
					if attempts == 2 && (!limitedBody.closed || time.Since(started) != time.Second) {
						t.Fatal("expected the rate-limited body closed before retrying after one second")
					}
					if attempts == 2 && scenario == "recovers" {
						return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(
							`{"status":200,"data":{"items":[{"time":"2026-04-01T04:05:06Z","pm25":0}]}}`))}, nil
					}
					if scenario == "canceled" {
						time.AfterFunc(100*time.Millisecond, cancel)
					}
					limitedBody = &trackedPROBody{}
					return &http.Response{StatusCode: 429, Body: limitedBody}, nil
				})}
				items, err := Extract(ctx, client, mac, key, start, end)
				if limitedBody == nil || !limitedBody.closed {
					t.Fatal("rate-limited response body was not closed")
				}
				switch scenario {
				case "recovers":
					if err != nil || len(items) != 1 || items[0].PM25 == nil || *items[0].PM25 != 0 || !items[0].Time.Equal(time.Date(2026, 4, 1, 4, 5, 6, 0, time.UTC)) {
						t.Fatalf("expected the legacy measurement, got %v, %v", items, err)
					}
				case "exhausted":
					if attempts != 2 || err == nil || !strings.Contains(err.Error(), "HTTP 429") {
						t.Fatalf("expected HTTP 429 after two attempts, got %v after %d", err, attempts)
					}
				case "canceled":
					if !errors.Is(err, context.Canceled) || time.Since(started) >= time.Second {
						t.Fatalf("expected prompt cancellation, got %v after %v", err, time.Since(started))
					}
				}
			})
		})
	}
}
