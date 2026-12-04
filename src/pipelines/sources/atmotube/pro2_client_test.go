package atmotube

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"
)

type roundTripFunc func(*http.Request) (*http.Response, error)

func (f roundTripFunc) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func fakePRO2Response(status int, body string) *http.Response {
	return &http.Response{StatusCode: status, Body: io.NopCloser(strings.NewReader(body))}
}

func TestWalkPRO2Pages(t *testing.T) {
	start := time.Date(2026, 1, 2, 3, 0, 0, 0, time.FixedZone("test", 3600))
	end := start.Add(time.Hour)
	const cursor = "next+/=?&start_date=override"
	var requests int
	var dates []string
	httpClient := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
		requests++
		if req.Method != "GET" || req.URL.Scheme != "https" || req.URL.Host != "api2.atmotube.com" || req.URL.Path != "/api/v1/measurements" {
			t.Fatalf("unexpected method or URL: %s %s", req.Method, req.URL)
		}
		query := req.URL.Query()
		if req.Header.Get("X-Api-Key") != "test-only-key" || strings.Contains(req.URL.String(), "test-only-key") {
			t.Fatal("expected key only in X-Api-Key")
		}
		for key, want := range map[string]string{
			"mac": "aabbccddeeff", "order": "ASC", "limit": "1440",
			"start_date": "2026-01-02T03:00:00+01:00", "end_date": "2026-01-02T04:00:00+01:00",
		} {
			if !reflect.DeepEqual(query[key], []string{want}) {
				t.Errorf("query[%q] = %q, want %q", key, query[key], want)
			}
		}
		switch requests {
		case 1:
			if query.Has("cursor") {
				t.Fatal("unexpected initial cursor")
			}
			return fakePRO2Response(200, `{"items":[{"date":"2026-01-02T02:03:00Z"}],"next_cursor":"`+cursor+`"}`), nil
		case 2:
			if !reflect.DeepEqual(dates, []string{"2026-01-02T02:03:00Z"}) {
				t.Fatalf("first page was not delivered before fetching the second: %v", dates)
			}
			if !reflect.DeepEqual(query["cursor"], []string{cursor}) {
				t.Fatalf("unexpected cursor: %q", query["cursor"])
			}
			return fakePRO2Response(200, `{"items":[{"date":"2026-01-02T02:04:00Z"}],"next_cursor":null}`), nil
		default:
			t.Fatal("fetched after the terminal page")
			return nil, nil
		}
	})}
	err := walkPRO2Pages(context.Background(), httpClient, "AA:BB:cc:dd:EE:ff", "test-only-key", start, end, func(page []pro2Measurement) error {
		for _, m := range page {
			dates = append(dates, m.Date.Format(time.RFC3339))
		}
		return nil
	})
	if err != nil || !reflect.DeepEqual(dates, []string{"2026-01-02T02:03:00Z", "2026-01-02T02:04:00Z"}) {
		t.Fatalf("got dates %v, error %v", dates, err)
	}
}

func TestWalkPRO2PagesSkipsUnconfiguredDevices(t *testing.T) {
	client := &http.Client{Transport: roundTripFunc(func(*http.Request) (*http.Response, error) {
		t.Fatal("an unconfigured device must not send a request")
		return nil, nil
	})}
	end := time.Now()
	for _, key := range []string{"", " \t\n"} {
		if err := walkPRO2Pages(t.Context(), client, "aabbccddeeff", key, end.Add(-time.Hour), end, func([]pro2Measurement) error {
			t.Fatal("an unconfigured device must not produce measurements")
			return nil
		}); err != nil {
			t.Fatal(err)
		}
	}
	if err := walkPRO2Pages(t.Context(), client, "aa:bb:cc:dd:ee:gg", "test-key", end.Add(-time.Hour), end, nil); err == nil {
		t.Fatal("expected invalid MAC error before issuing a request")
	}
}

func TestWalkPRO2PagesRejectsUnsafeResponses(t *testing.T) {
	const key = "fake-credential"
	const responseDetail = "private-response-content"
	const okPage = `{"items":[],"next_cursor":null}`
	cases := []struct {
		name, want string
		roundTrip  roundTripFunc
	}{
		{"non-2xx", "HTTP 429", func(*http.Request) (*http.Response, error) {
			res := fakePRO2Response(429, key+responseDetail)
			res.Status = "429 " + responseDetail
			return res, nil
		}},
		{"redirect", "HTTP 302", func(*http.Request) (*http.Response, error) {
			res := fakePRO2Response(302, responseDetail)
			res.Header = http.Header{"Location": {"https://redirect.invalid/" + key}}
			return res, nil
		}},
		{"timeout", "timed out", func(req *http.Request) (*http.Response, error) {
			<-req.Context().Done()
			return nil, fmt.Errorf("%s %s: %w", key, responseDetail, req.Context().Err())
		}},
		{"transport", "request failed", func(*http.Request) (*http.Response, error) {
			return nil, errors.New(key + responseDetail)
		}},
		{"malformed date", "invalid PRO 2 measurement page", func(*http.Request) (*http.Response, error) {
			return fakePRO2Response(200, `{"items":[{"date":"`+key+responseDetail+`"}]}`), nil
		}},
		{"missing date", "missing a date", func(*http.Request) (*http.Response, error) {
			return fakePRO2Response(200, `{"items":[{"date":null}]}`), nil
		}},
		{"trailing body", "invalid PRO 2 measurement page", func(*http.Request) (*http.Response, error) {
			return fakePRO2Response(200, okPage+` {}`), nil
		}},
		{"oversized body", "response exceeds size limit", func(*http.Request) (*http.Response, error) {
			return fakePRO2Response(200, okPage+strings.Repeat(" ", pro2MaxPageBytes)), nil
		}},
		{"oversized cursor", "cursor exceeds size limit", func(*http.Request) (*http.Response, error) {
			return fakePRO2Response(200, `{"items":[],"next_cursor":"`+strings.Repeat("x", pro2MaxCursorBytes+1)+`"}`), nil
		}},
		{"too many items", "invalid PRO 2 measurement page", func(*http.Request) (*http.Response, error) {
			return fakePRO2Response(200, `{"items":[`+strings.Repeat(`{"date":"2026-01-02T03:04:05Z"},`, pro2PageSize)+`{"date":"2026-01-02T03:04:05Z"}]}`), nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			requests := 0
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				requests++
				if requests != 1 {
					t.Fatal("failure should not cause a redirect or another page request")
				}
				return tc.roundTrip(req)
			})}
			if tc.name == "timeout" {
				client.Timeout = 10 * time.Millisecond
			}
			end := time.Now()
			err := walkPRO2Pages(t.Context(), client, "aabbccddeeff", key, end.Add(-time.Hour), end, func([]pro2Measurement) error {
				t.Fatal("an invalid page must not be delivered")
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("got %v, want an error containing %q", err, tc.want)
			}
			if strings.Contains(err.Error(), key) || strings.Contains(err.Error(), responseDetail) {
				t.Fatalf("error reveals request credential or response details: %v", err)
			}
		})
	}
}

func TestWalkPRO2PagesBoundsPagination(t *testing.T) {
	for _, tc := range []struct {
		name, want       string
		requests, loaded int
		cursor           func(int) string
	}{
		{"cycle", "repeated PRO 2 cursor", 3, 2, func(n int) string { return fmt.Sprint(n % 2) }},
		{"page budget", "pagination exceeded page limit", pro2MaxPages, pro2MaxPages, func(n int) string { return fmt.Sprint(n) }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var requested, loaded int
			client := &http.Client{Transport: roundTripFunc(func(req *http.Request) (*http.Response, error) {
				if requested > 0 && req.URL.Query().Get("cursor") != tc.cursor(requested) {
					t.Fatal("request did not reuse the previous page's cursor")
				}
				requested++
				if requested > tc.requests {
					t.Fatal("requested too many pages")
				}
				return fakePRO2Response(200, fmt.Sprintf(`{"items":[],"next_cursor":%q}`, tc.cursor(requested))), nil
			})}
			end := time.Now()
			err := walkPRO2Pages(t.Context(), client, "aabbccddeeff", "test-key", end.Add(-time.Hour), end, func([]pro2Measurement) error {
				loaded++
				return nil
			})
			if err == nil || !strings.Contains(err.Error(), tc.want) || requested != tc.requests || loaded != tc.loaded {
				t.Fatalf("got %d requests, %d loaded, error %v; want %d requests, %d loaded and %q", requested, loaded, err, tc.requests, tc.loaded, tc.want)
			}
		})
	}
}
