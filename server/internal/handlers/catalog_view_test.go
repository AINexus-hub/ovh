package handlers

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
)

func TestCatalogPriceView(t *testing.T) {
	state := newTGTestState(t)
	raw := `{"catalogId":42,"locale":{"currencyCode":"CAD","subsidiary":"CA"},"products":["` + strings.Repeat("x", 2000) + `"],
	"plans":[{"planCode":"server","addonFamilies":[{"name":"memory","addons":["ram"],"default":"ram"}],"pricings":[
	{"mode":"default","interval":1,"intervalUnit":"month","capacities":["installation"],"price":999000000},
	{"mode":"default","interval":12,"intervalUnit":"month","price":8},
	{"mode":"promo","interval":1,"intervalUnit":"month","price":9},
	{"mode":"default","interval":1,"intervalUnit":"month","price":100000001,"tax":12345678}]}],
	"addons":[{"planCode":"ram","pricings":[{"mode":"default","interval":1,"intervalUnit":"month","price":0}]}]}`
	if err := state.DB.UpsertCatalog("CA", raw); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.GET("/catalog", GetCatalog(state))
	get := func(view, accept string) *httptest.ResponseRecorder {
		req := httptest.NewRequest("GET", "/catalog?subsidiary=CA&view="+view, nil)
		req.Header.Set("Accept-Encoding", accept)
		w := httptest.NewRecorder()
		r.ServeHTTP(w, req)
		if w.Code != 200 || w.Header().Get("Vary") != "Accept-Encoding" || w.Header().Get("X-Cache-Age-Seconds") == "" {
			t.Fatalf("unexpected response %v", w)
		}
		return w
	}
	w := get("prices", "")
	var got struct {
		Locale struct{ CurrencyCode string }
		Plans  []struct {
			Pricings      []struct{ Price, Tax int64 }
			AddonFamilies []struct{ Default string }
		}
		Addons []struct{ Pricings []struct{ Price int64 } }
	}
	if err := json.Unmarshal(w.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(w.Body.String(), "products") || got.Locale.CurrencyCode != "CAD" ||
		len(got.Plans) != 1 || len(got.Plans[0].Pricings) != 2 ||
		got.Plans[0].Pricings[0].Price != 999000000 || got.Plans[0].Pricings[1].Price != 100000001 ||
		got.Plans[0].Pricings[1].Tax != 12345678 || len(got.Plans[0].AddonFamilies) != 1 ||
		got.Plans[0].AddonFamilies[0].Default != "ram" || len(got.Addons) != 1 ||
		len(got.Addons[0].Pricings) != 1 || got.Addons[0].Pricings[0].Price != 0 {
		t.Fatalf("wrong price view: %s", w.Body)
	}
	if plain := get("", "gzip;q=0"); plain.Header().Get("Content-Encoding") != "" || plain.Body.String() != raw {
		t.Fatal("original catalog changed")
	}
	compressed := get("", "gzip, br")
	if compressed.Header().Get("Content-Encoding") != "gzip" {
		t.Fatal("missing gzip")
	}
	z, err := gzip.NewReader(bytes.NewReader(compressed.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	decoded, err := io.ReadAll(z)
	if err != nil || string(decoded) != raw {
		t.Fatalf("invalid gzip: %v", err)
	}
}
