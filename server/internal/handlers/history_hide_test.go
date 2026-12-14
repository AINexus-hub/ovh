package handlers

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/ovh-buy/server/internal/types"
)

func TestHidePurchaseHistoryEntry(t *testing.T) {
	st, _ := newWatchTestMonitor(t)
	st.History = []types.PurchaseHistoryEntry{
		{ID: "first", TaskID: "task", Status: "success", OrderID: "123", OrderStatus: "notPaid"},
		{ID: "second", Status: "failed"},
	}
	// A just-created entry may not have been saved yet.
	r := gin.New()
	r.GET("/purchase-history", GetPurchaseHistory(st))
	r.DELETE("/purchase-history/:id", HidePurchaseHistoryEntry(st))
	request := func(method, path string, status int) *httptest.ResponseRecorder {
		t.Helper()
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(method, path, nil))
		if w.Code != status {
			t.Fatalf("%s %s: got %d, want %d: %s", method, path, w.Code, status, w.Body)
		}
		return w
	}
	request(http.MethodDelete, "/purchase-history/unknown", http.StatusNotFound)
	request(http.MethodDelete, "/purchase-history/first", http.StatusOK)
	request(http.MethodDelete, "/purchase-history/first", http.StatusOK)

	// A later save and reload must not unhide the row or remove the underlying order data.
	if err := st.SaveHistory(); err != nil {
		t.Fatal(err)
	}
	st.LoadAll()
	w := request(http.MethodGet, "/purchase-history", http.StatusOK)
	var history []types.PurchaseHistoryEntry
	if err := json.Unmarshal(w.Body.Bytes(), &history); err != nil {
		t.Fatal(err)
	}
	byID := make(map[string]types.PurchaseHistoryEntry)
	for _, h := range history {
		byID[h.ID] = h
	}
	first, second := byID["first"], byID["second"]
	if len(history) != 2 || !first.Hidden || first.OrderID != "123" || first.OrderStatus != "notPaid" || first.TaskID != "task" || second.ID == "" || second.Hidden {
		t.Fatalf("only the selected row's visibility should change: %+v", history)
	}
}

func TestHidePurchaseHistoryEntryWriteFailure(t *testing.T) {
	st, _ := newWatchTestMonitor(t)
	st.History = []types.PurchaseHistoryEntry{{ID: "keep", Status: "failed"}}
	if err := st.DB.Close(); err != nil {
		t.Fatal(err)
	}
	r := gin.New()
	r.DELETE("/purchase-history/:id", HidePurchaseHistoryEntry(st))
	w := httptest.NewRecorder()
	r.ServeHTTP(w, httptest.NewRequest(http.MethodDelete, "/purchase-history/keep", nil))
	if w.Code != http.StatusInternalServerError || st.History[0].Hidden {
		t.Fatalf("failed write must leave the row visible: status %d, history %+v", w.Code, st.History)
	}
}
