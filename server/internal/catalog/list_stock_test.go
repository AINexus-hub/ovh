package catalog

import (
	"io"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/ovh-buy/server/internal/ovh"
	"github.com/ovh-buy/server/internal/types"
)

func TestServerListBulkAndFallback(t *testing.T) {
	for _, tc := range []struct {
		name, bulk  string
		wantSingles int32
	}{
		{"complete", `[{"planCode":"a","datacenters":[{"datacenter":"gra","availability":"unavailable"}]},{"planCode":"a","datacenters":[{"datacenter":"gra","availability":"1H"}]},{"planCode":"b","datacenters":[{"datacenter":"bhs","availability":"unknown"}]}]`, 0},
		{"missing b", `[{"planCode":"a","datacenters":[{"datacenter":"gra","availability":"1H"}]}]`, 1},
		{"invalid bulk", `invalid`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var bulk, singles atomic.Int32
			transport := cpuCatalogTransport(func(req *http.Request) (*http.Response, error) {
				var body string
				switch {
				case strings.HasSuffix(req.URL.Path, "/eco"):
					body = `{"plans":[{"planCode":"a"},{"planCode":"b"}]}`
				case strings.HasSuffix(req.URL.Path, "/availabilities"):
					if req.URL.Hostname() != "ca.api.ovh.com" || req.Header.Get("X-Ovh-Signature") != "" {
						t.Errorf("unexpected inventory request %v", req.URL)
					}
					switch req.URL.Query().Get("planCode") {
					case "":
						bulk.Add(1)
						body = tc.bulk
					case "a":
						singles.Add(1)
						body = `[{"datacenters":[{"datacenter":"gra","availability":"1H"}]}]`
					case "b":
						singles.Add(1)
						body = `[{"datacenters":[{"datacenter":"bhs","availability":"unknown"}]}]`
					}
				default:
					t.Errorf("unexpected path %s", req.URL)
				}
				return &http.Response{StatusCode: 200, Header: http.Header{}, Body: io.NopCloser(strings.NewReader(body)), Request: req}, nil
			})
			original := http.DefaultTransport
			http.DefaultTransport = transport
			t.Cleanup(func() { http.DefaultTransport = original })
			state := testState(t)
			state.Accounts = []types.OVHAccount{{ID: "ca", Zone: "CA", Endpoint: "ovh-ca", AppKey: "fixture", AppSecret: "fixture", ConsumerKey: "fixture"}}
			state.OVH = ovh.NewFactory(nil, state.FindAccount)
			client, err := state.OVH.ClientFor("ca")
			if err != nil {
				t.Fatal(err)
			}
			client.Client = &http.Client{Transport: transport}
			got, failed := LoadServerList(state, "ca")
			if bulk.Load() != 1 || singles.Load() != tc.wantSingles || failed != 0 || len(got) != 2 {
				t.Fatalf("bulk=%d singles=%d failures=%d plans=%d", bulk.Load(), singles.Load(), failed, len(got))
			}
			a, b := got[0].Datacenters, got[1].Datacenters
			if len(a) == 0 || a[len(a)-1].Availability != "1H" || len(b) != 1 || b[0].Datacenter != "bhs" || got[0].StockStale || got[1].StockStale {
				t.Fatalf("incorrect inventory: %+v", got)
			}
			if tc.wantSingles == 0 && (len(a) != 2 || a[0].Availability != "unavailable") {
				t.Fatalf("lost variants: %+v", a)
			}
		})
	}
}
