package price

import (
	"encoding/json"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/ovh-buy/server/internal/app"
	"github.com/ovh-buy/server/internal/logger"
	"github.com/ovh-buy/server/internal/storage"
	"github.com/ovh-buy/server/internal/types"
)

type quoteTransport func(*http.Request) (*http.Response, error)

func (f quoteTransport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestQuoteConfigurationRetryAndCache(t *testing.T) {
	for _, tc := range []struct {
		name                string
		os, region          []int
		degraded, transient bool
	}{
		{"region recovers", []int{200}, []int{500, 200}, false, false},
		{"region still unavailable", []int{200}, []int{500, 503}, true, true},
		{"os rate limited", []int{429, 429}, []int{200}, true, true},
		{"invalid region", []int{200}, []int{400}, true, false},
		{"permanent rejection on retry", []int{200}, []int{502, 400}, true, false},
		{"invalid os then region outage", []int{400}, []int{500}, true, false},
		{"os outage then invalid region", []int{504, 504}, []int{400}, true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			lg := logger.New(filepath.Join(dir, "test.log"), slog.New(slog.NewTextHandler(io.Discard, nil)))
			st := app.NewState(storage.Paths{DataDir: dir}, nil, lg, nil)
			acc := types.OVHAccount{ID: dir, Endpoint: "ovh-us", Zone: "US", AppKey: "test", AppSecret: "test", ConsumerKey: "test"}
			st.Accounts = []types.OVHAccount{acc}
			client, err := st.OVH.ClientForAccount(acc)
			if err != nil {
				t.Fatal(err)
			}
			codes := map[string][]int{"dedicated_datacenter": {200}, "dedicated_os": tc.os, "region": tc.region}
			carts := 0
			transport := quoteTransport(func(r *http.Request) (*http.Response, error) {
				path := r.URL.Path
				status, body := 200, `{}`
				switch {
				case strings.HasSuffix(path, "/auth/time"):
					body = fmt.Sprint(time.Now().Unix())
				case strings.HasSuffix(path, "/order/catalog/public/eco"):
					body = `{"plans":[{"planCode":"plan-us","configurations":[{"name":"region","values":["united_states"]}]}]}`
				case strings.HasSuffix(path, "/order/cart") && r.Method == "POST":
					carts++
					body = `{"cartId":"quote"}`
				case strings.HasSuffix(path, "/quote/eco"):
					body = `{"itemId":1}`
				case strings.HasSuffix(path, "/quote/item/1/configuration"):
					var cfg struct{ Label, Value string }
					if err := json.NewDecoder(r.Body).Decode(&cfg); err != nil {
						return nil, err
					}
					if cfg.Label == "region" && cfg.Value != "united_states" {
						t.Errorf("unexpected region %q", cfg.Value)
					}
					if carts == 1 {
						pending := codes[cfg.Label]
						if len(pending) == 0 {
							t.Fatalf("unexpected configuration attempt for %s", cfg.Label)
						}
						status, codes[cfg.Label] = pending[0], pending[1:]
						if status != 200 {
							body = `{"message":"fixture error"}`
						}
					}
				case strings.HasSuffix(path, "/quote/assign"), r.Method == "DELETE":
				case strings.HasSuffix(path, "/order/cart/quote"):
					body = `{"items":[1]}`
				case strings.HasSuffix(path, "/quote/item/1"):
					body = `{"itemId":1,"duration":"P1M"}`
				case strings.HasSuffix(path, "/quote/summary"):
					body = `{"prices":{"withTax":{"value":30,"currencyCode":"USD"}}}`
				default:
					return nil, fmt.Errorf("unexpected request %s %s", r.Method, path)
				}
				return &http.Response{StatusCode: status, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: r}, nil
			})
			original := http.DefaultTransport
			t.Cleanup(func() { http.DefaultTransport = original })
			http.DefaultTransport = transport
			client.Client = &http.Client{Transport: transport}
			quote := func() Result { return GetInternalCached(st, acc.ID, "plan-us", "vin", nil, "P1M") }
			first := quote()
			if !first.Success || first.Degraded != tc.degraded || first.Transient != tc.transient || carts != 1 {
				t.Fatalf("first quote = %+v, carts = %d", first, carts)
			}
			for label, pending := range codes {
				if len(pending) != 0 {
					t.Fatalf("missing attempts for %s: %v", label, pending)
				}
			}
			second := quote()
			if tc.transient {
				if carts != 2 || !second.Success || second.Degraded || second.Transient {
					t.Fatalf("expected a fresh quote after transient error, got %+v, carts = %d", second, carts)
				}
			} else if carts != 1 || second.Degraded != tc.degraded {
				t.Fatalf("expected cached result, got %+v, carts = %d", second, carts)
			}
		})
	}
}
