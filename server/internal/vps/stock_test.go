package vps

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/ovh-buy/server/internal/notify"

	"github.com/ovh-buy/server/internal/types"
)

func sampleStock(sub *types.VPSSubscription, general, linux, windows string) stockChanges {
	var changes stockChanges
	changes.observe(sub, map[string]interface{}{
		"status": general, "linuxStatus": linux, "windowsStatus": windows,
	}, "US-WEST-OR", "us-west-hil", 0, len(sub.LastStatus) == 0)
	return changes
}

func TestIndependentSystemRestocks(t *testing.T) {
	const yes, no = "available", "out-of-stock"
	sub := types.VPSSubscription{MonitorLinux: true, MonitorWindows: true, AutoOrder: true, LastStatus: map[string]string{}}
	first := sampleStock(&sub, no, no, no)
	if len(first.initial) != 2 || len(first.orders) != 0 {
		t.Fatalf("wrong initial state: %+v", first)
	}
	windows := sampleStock(&sub, yes, no, yes)
	if len(windows.orders) != 0 || len(windows.available) != 1 || windows.available[0].family != "Windows" {
		t.Fatalf("Windows-only stock triggered a Linux order or lost its notification: %+v", windows)
	}
	linux := sampleStock(&sub, yes, yes, yes)
	if len(linux.orders) != 1 || linux.orders[0]["os"] != "Linux" || len(linux.available) != 1 {
		t.Fatalf("Linux transition hidden by continuous Windows stock: %+v", linux)
	}
	if len(sub.History) != 2 || sub.History[1]["os"] != "Linux" {
		t.Fatalf("incorrect per-OS history: %+v", sub.History)
	}
	if next := sampleStock(&sub, yes, "", yes); len(next.unavailable) != 0 {
		t.Fatal("missing stock field caused a spurious outage")
	}
	if next := sampleStock(&sub, yes, yes, yes); len(next.orders) != 0 {
		t.Fatal("API recovery caused a duplicate order")
	}
	if next := sampleStock(&sub, yes, no, yes); len(next.unavailable) != 1 || next.unavailable[0].family != "Linux" {
		t.Fatalf("missed Linux outage: %+v", next)
	}
}

func TestStockImageAndMigration(t *testing.T) {
	const yes, no = "available", "out-of-stock"
	sub := types.VPSSubscription{MonitorLinux: true, MonitorWindows: true, AutoOrder: true, OS: "Windows Server 2025 Standard (Desktop)", LastStatus: map[string]string{"us-west-hil": no}}
	if next := sampleStock(&sub, yes, no, yes); len(next.orders) != 0 || len(next.available) != 0 {
		t.Fatal("old aggregate baseline triggered a purchase")
	}
	if next := sampleStock(&sub, no, yes, yes); len(next.orders) != 0 || len(next.unavailable) != 1 || len(next.available) != 1 {
		t.Fatalf("image unavailable or other OS restock triggered the wrong event: %+v", next)
	}
	if next := sampleStock(&sub, yes, yes, yes); len(next.orders) != 1 || next.orders[0]["os"] != "Windows" {
		t.Fatalf("Windows image did not trigger: %+v", next)
	}
	linuxOnly := types.VPSSubscription{MonitorLinux: true, AutoOrder: true, LastStatus: map[string]string{}}
	if first := sampleStock(&linuxOnly, yes, no, yes); len(first.initial) != 1 || first.initial[0].status != no || len(first.orders) > 0 {
		t.Fatalf("Linux-only subscription incorrectly reported Windows stock: %+v", first)
	}
}

func TestVPSStockWebhookIncludesReferenceWithoutMonitoringIt(t *testing.T) {
	state := lifecycleState(t)
	type payload struct {
		Text  string          `json:"text"`
		Stock notify.VPSStock `json:"vpsStock"`
	}
	received := make(chan payload, 1)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var p payload
		if err := json.NewDecoder(r.Body).Decode(&p); err != nil {
			t.Error(err)
		}
		received <- p
		w.WriteHeader(http.StatusOK)
	}))
	defer srv.Close()
	if err := state.Config.Set(types.Config{NotifyWebhookURL: srv.URL}); err != nil {
		t.Fatal(err)
	}
	sub := types.VPSSubscription{PlanCode: "vps-2027-model4", MonitorLinux: true, LastStatus: map[string]string{}}
	first := sampleStock(&sub, "available", "out-of-stock", "available")
	if !sendSummaryNotification(state, &sub, "us", first.initial, "initial") {
		t.Fatal("notification not delivered")
	}
	p := <-received
	s := p.Stock
	if !strings.Contains(p.Text, "Linux · 无货") || strings.Contains(p.Text, "Windows") || s.Kind != "initial" || s.PlanCode != sub.PlanCode || s.Subsidiary != "US" || len(s.Datacenters) != 1 || strings.Join(s.Monitored, ",") != "Linux" {
		t.Fatalf("wrong stock payload: %+v", p)
	}
	if _, err := time.Parse(time.RFC3339, s.Time); err != nil {
		t.Fatal(err)
	}
	dc := s.Datacenters[0]
	if dc.Name != "US-WEST-OR" || dc.Code != "us-west-hil" || dc.Linux != "out-of-stock" || dc.Windows != "available" || strings.Join(dc.Events, ",") != "Linux" {
		t.Fatalf("wrong datacenter: %+v", dc)
	}
	next := sampleStock(&sub, "out-of-stock", "out-of-stock", "out-of-stock")
	if len(sub.LastStatus) != 1 || len(next.unavailable) != 0 || len(next.orders) != 0 {
		t.Fatal("reference stock triggered an event")
	}
}

func TestStockSummaryGroupsChangesByDC(t *testing.T) {
	sub := types.VPSSubscription{MonitorLinux: true, MonitorWindows: true, LastStatus: map[string]string{}}
	first := sampleStock(&sub, "available", "out-of-stock", "available")
	s := stockSummary(&sub, first.initial)
	if len(s.Datacenters) != 1 || strings.Join(s.Datacenters[0].Events, ",") != "Linux,Windows" {
		t.Fatalf("duplicate or missing datacenter: %+v", s)
	}
	next := sampleStock(&sub, "available", "available", "out-of-stock")
	up := stockSummary(&sub, next.available)
	down := stockSummary(&sub, next.unavailable)
	if strings.Join(up.Datacenters[0].Events, ",") != "Linux" || strings.Join(down.Datacenters[0].Events, ",") != "Windows" {
		t.Fatal("opposite events were merged")
	}
}

func TestStockSelectionValidation(t *testing.T) {
	if ValidateStockSelection(false, false, false, "") == nil || ValidateStockSelection(false, true, true, "") == nil || ValidateStockSelection(true, false, true, "Windows Server 2025") == nil {
		t.Fatal("missing OS or contradictory order/monitor selection accepted")
	}
	if ValidateStockSelection(false, true, true, "Windows Server 2025") != nil || ValidateStockSelection(true, true, true, "Ubuntu 26.04") != nil {
		t.Fatal("matching OS rejected")
	}
	if os := defaultVPSOS([]string{"Windows Server 2025", "AlmaLinux 9 - cPanel"}); os != "" {
		t.Fatalf("unexpected fallback for Linux: %s", os)
	}
}
