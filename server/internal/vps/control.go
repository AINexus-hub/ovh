package vps

import (
	"errors"
	"maps"
	"reflect"

	"github.com/ovh-buy/server/internal/app"
	"github.com/ovh-buy/server/internal/types"
)

var ErrAlreadySubscribed = errors.New("该VPS套餐已订阅")

// AddSubscription 先持久化再交给监控循环。旧订阅、重启和编辑不获得现货下单授权。
func AddSubscription(state *app.State, sub types.VPSSubscription) error {
	if err := state.SaveBlocked("vps_subscriptions"); err != nil {
		return err
	}
	saveSubsMu.Lock()
	defer saveSubsMu.Unlock()
	state.VPSSubsMu.Lock()
	defer state.VPSSubsMu.Unlock()
	for _, current := range state.VPSSubscriptions {
		if current.ID == sub.ID || (current.PlanCode == sub.PlanCode && NormalizeSubsidiary(current.OvhSubsidiary) == sub.OvhSubsidiary) {
			return ErrAlreadySubscribed
		}
	}
	if err := state.DB.UpsertVPSSubscription(sub); err != nil {
		return err
	}
	runningMu.Lock()
	defer runningMu.Unlock()
	if sub.AutoOrder && sub.AutoOrderAccountID != "" {
		sub.InitialOrderGeneration = generation
		if !running {
			sub.InitialOrderGeneration++
		}
	}
	state.VPSSubscriptions = append(state.VPSSubscriptions, sub)
	if running && sub.AutoOrder {
		select {
		case loopWake <- struct{}{}:
		default:
		}
	}
	return nil
}

func subscriptionCurrent(state *app.State, snapshot *types.VPSSubscription) bool {
	state.VPSSubsMu.Lock()
	defer state.VPSSubsMu.Unlock()
	for _, live := range state.VPSSubscriptions {
		if live.ID == snapshot.ID {
			return live.Revision == snapshot.Revision
		}
	}
	return false
}

// Only observations from the current configuration may replace the live baseline.
func saveObservation(state *app.State, snapshot *types.VPSSubscription) error {
	if len(snapshot.History) > 100 {
		snapshot.History = snapshot.History[len(snapshot.History)-100:]
	}
	state.VPSSubsMu.Lock()
	var previous types.VPSSubscription
	found := false
	for i := range state.VPSSubscriptions {
		live := &state.VPSSubscriptions[i]
		if live.ID == snapshot.ID && live.Revision == snapshot.Revision {
			// 满 100 条后长度不再变化，仍要比较内容，不能漏掉滚动历史。
			if maps.Equal(live.LastStatus, snapshot.LastStatus) && reflect.DeepEqual(live.History, snapshot.History) {
				state.VPSSubsMu.Unlock()
				return nil
			}
			previous, found = *live, true
			live.LastStatus, live.History = snapshot.LastStatus, snapshot.History
			break
		}
	}
	state.VPSSubsMu.Unlock()
	if !found {
		return nil
	}
	if err := SaveSubscriptions(state); err != nil {
		state.VPSSubsMu.Lock()
		for i := range state.VPSSubscriptions {
			live := &state.VPSSubscriptions[i]
			if live.ID == snapshot.ID && live.Revision == snapshot.Revision {
				live.LastStatus, live.History = previous.LastStatus, previous.History
				break
			}
		}
		state.VPSSubsMu.Unlock()
		return err
	}
	return nil
}

func disableAutoOrder(state *app.State, snapshot types.VPSSubscription) {
	state.VPSSubsMu.Lock()
	for i := range state.VPSSubscriptions {
		live := &state.VPSSubscriptions[i]
		if live.ID == snapshot.ID && live.Revision == snapshot.Revision {
			live.AutoOrder, live.AutoPay = false, false
			live.Revision++
			break
		}
	}
	state.VPSSubsMu.Unlock()
	if err := SaveSubscriptions(state); err != nil {
		state.Logger.Error("保存 VPS 自动下单停止状态失败: "+err.Error(), "vps_purchase")
	}
}

func InvalidateAccountChecks(state *app.State, accountID string) {
	state.VPSSubsMu.Lock()
	defer state.VPSSubsMu.Unlock()
	for i := range state.VPSSubscriptions {
		sub := &state.VPSSubscriptions[i]
		if sub.AutoOrderAccountID == accountID {
			sub.Revision++
			state.UnregisterTaskCancel("vps:" + sub.ID)
		}
	}
}
