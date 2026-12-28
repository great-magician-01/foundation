package cloud

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/great-magician-01/foundation/internal/model"
)

func TestCloudRetryAfterSupportsHTTPDate(t *testing.T) {
	cases := []struct {
		name      string
		header    string
		wantExact time.Duration
		wantRange [2]time.Duration // min inclusive, max inclusive (0,0 means expect 0)
	}{
		{"integer seconds", "7", 7 * time.Second, [2]time.Duration{}},
		{"http date future", time.Now().Add(30 * time.Second).UTC().Format(http.TimeFormat), 0, [2]time.Duration{25 * time.Second, 30 * time.Second}},
		{"http date past", time.Now().Add(-1 * time.Minute).UTC().Format(http.TimeFormat), 0, [2]time.Duration{}},
		{"invalid", "not-a-date", 0, [2]time.Duration{}},
		{"zero", "0", 0, [2]time.Duration{}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", tc.header)
				w.WriteHeader(http.StatusTooManyRequests)
				_, _ = w.Write([]byte(`{"error":{"code":"rate_limited","message":"slow down"}}`))
			}))
			defer srv.Close()
			c := NewClient(srv.URL, "tok", 2*time.Second)
			err := c.AckFollowResult(t.Context(), model.FollowResult{FollowRunID: "fr"})
			var apiErr *Error
			if !errors.As(err, &apiErr) {
				t.Fatalf("expected *Error, got %v", err)
			}
			if tc.wantExact != 0 {
				if apiErr.RetryAfter != tc.wantExact {
					t.Fatalf("RetryAfter = %v, want %v", apiErr.RetryAfter, tc.wantExact)
				}
				return
			}
			if tc.wantRange[1] == 0 {
				if apiErr.RetryAfter != 0 {
					t.Fatalf("RetryAfter = %v, want 0", apiErr.RetryAfter)
				}
				return
			}
			if apiErr.RetryAfter < tc.wantRange[0] || apiErr.RetryAfter > tc.wantRange[1] {
				t.Fatalf("RetryAfter = %v, want in [%v, %v]", apiErr.RetryAfter, tc.wantRange[0], tc.wantRange[1])
			}
		})
	}
}

func TestCloudErrorMessageUTF8Boundary(t *testing.T) {
	// 599 'a' bytes puts the first byte of '中' at byte 600: naive [:600] splits it.
	msg := strings.Repeat("a", 599) + "中文"
	body := `{"error":{"code":"bad_request","message":"` + msg + `"}}`
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadRequest)
		_, _ = w.Write([]byte(body))
	}))
	defer srv.Close()
	c := NewClient(srv.URL, "tok", 2*time.Second)
	err := c.UploadEdition(t.Context(), model.EditionPayload{})
	var apiErr *Error
	if !errors.As(err, &apiErr) {
		t.Fatalf("expected *Error, got %v", err)
	}
	if !utf8.ValidString(apiErr.Message) || !utf8.ValidString(err.Error()) || len(apiErr.Message) > 600 {
		t.Fatalf("Message invalid UTF-8 or too long (%d bytes): %q", len(apiErr.Message), apiErr.Message)
	}
	if strings.ContainsRune(apiErr.Message, '\x00') {
		t.Fatalf("Message contains NUL")
	}

	// Raw non-JSON body with NUL and partial UTF-8 at truncation boundary.
	raw := append([]byte(strings.Repeat("b", 598)), 0x00, 0xe4, 0xb8, 0xad, 0xff)
	srvRaw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusBadGateway)
		_, _ = w.Write(raw)
	}))
	defer srvRaw.Close()
	err = NewClient(srvRaw.URL, "tok", 2*time.Second).UploadEdition(t.Context(), model.EditionPayload{})
	if !errors.As(err, &apiErr) || !utf8.ValidString(apiErr.Message) || strings.ContainsRune(apiErr.Message, '\x00') {
		t.Fatalf("raw body message not cleaned: %v", err)
	}
}
