package vps

import (
	"fmt"
	"strings"
	"time"

	"github.com/ovh-buy/server/internal/notify"
	"github.com/ovh-buy/server/internal/types"
)

const (
	linuxOS   = "Linux"
	windowsOS = "Windows"
)

// OVH 按 Windows / 非 Windows 区分库存。未指定镜像时购物车只选 Linux。
func imageFamily(image string) string {
	if strings.HasPrefix(strings.ToLower(strings.TrimSpace(image)), "windows") {
		return windowsOS
	}
	return linuxOS
}

func ValidateStockSelection(linux, windows, autoOrder bool, image string) error {
	if !linux && !windows {
		return fmt.Errorf("请至少选择一个监控系统")
	}
	if autoOrder && !((imageFamily(image) == linuxOS && linux) || (imageFamily(image) == windowsOS && windows)) {
		return fmt.Errorf("自动下单的安装系统必须在监控范围内（默认镜像为 Linux）")
	}
	return nil
}

func knownStock(status string) bool {
	switch status {
	case "available", "out-of-stock", "out-of-stock-preorder-allowed", "unavailable":
		return true
	}
	return false
}

// 同一机房两个系统同时发生变化时只显示一张卡。分别生成补货与下架邮件，
// 避免把另一个系统的存量或反向变化当成这次的通知原因。
func stockSummary(sub *types.VPSSubscription, events []stockEvent) *notify.VPSStock {
	if !sub.MonitorLinux && !sub.MonitorWindows {
		return nil // 早期综合库存沿用普通通知
	}
	summary := &notify.VPSStock{PlanCode: sub.PlanCode}
	if sub.MonitorLinux {
		summary.Monitored = append(summary.Monitored, linuxOS)
	}
	if sub.MonitorWindows {
		summary.Monitored = append(summary.Monitored, windowsOS)
	}
	byCode := make(map[string]int)
	for _, event := range events {
		stock := event.stock
		i, ok := byCode[stock.Code]
		if !ok {
			i = len(summary.Datacenters)
			byCode[stock.Code] = i
			summary.Datacenters = append(summary.Datacenters, stock)
		}
		dc := &summary.Datacenters[i]
		dc.Events = append(dc.Events, event.family)
	}
	return summary
}

type stockEvent struct {
	stock          notify.VPSStockDC
	family, status string
}

type stockChanges struct {
	orderInitial                    bool // 仅新建订阅的首轮授权，不从空基线本身推断
	initial, available, unavailable []stockEvent
	orders                          []map[string]interface{}
}

// 两个系统各自记录基线。不能用旧的综合状态推断首次分系统观测的跳变，
// 否则升级时就可能把已有库存当成新补货并自动下单。
func (changes *stockChanges) observe(sub *types.VPSSubscription, dc map[string]interface{}, name, code string, days int, first bool) {
	general, _ := dc["status"].(string)
	if !sub.MonitorLinux && !sub.MonitorWindows {
		// 兼容早期没有系统标记的订阅：保留综合通知，但不据此触发订单。
		changes.record(sub, notify.VPSStockDC{Name: name, Code: code, Days: days}, "", general, first, false)
		return
	}
	// 两种系统取自同一次查询。未监控的系统只作邮件对照，不写入基线或下单队列。
	stock := notify.VPSStockDC{Name: name, Code: code, Days: days}
	stock.Linux, _ = dc["linuxStatus"].(string)
	stock.Windows, _ = dc["windowsStatus"].(string)
	target := imageFamily(sub.OS)
	if strings.TrimSpace(sub.OS) != "" && !vpsStockAvailable(general) {
		if target == linuxOS && vpsStockAvailable(stock.Linux) {
			stock.Linux = general
		}
		if target == windowsOS && vpsStockAvailable(stock.Windows) {
			stock.Windows = general
		}
	}
	if sub.MonitorLinux {
		changes.record(sub, stock, linuxOS, stock.Linux, first, target == linuxOS)
	}
	if sub.MonitorWindows {
		changes.record(sub, stock, windowsOS, stock.Windows, first, target == windowsOS)
	}
}

func (changes *stockChanges) record(sub *types.VPSSubscription, stock notify.VPSStockDC, family, status string, first, target bool) {
	name, code := stock.Name, stock.Code
	// 不把接口缺字段或未知值记作缺货，以免恢复后误下单。
	if !knownStock(status) {
		return
	}
	key := code
	if family != "" {
		key += "|" + family
	}
	old, seen := sub.LastStatus[key]
	if family == "" && !seen {
		old, seen = sub.LastStatus[name]
	}
	seen = seen && knownStock(old)
	sub.LastStatus[key] = status
	inStock := vpsStockAvailable(status)
	if seen && vpsStockAvailable(old) == inStock {
		return
	}
	event := stockEvent{stock: stock, family: family, status: status}
	var previous interface{}
	changeType := "available"
	if !seen {
		if !first {
			return
		}
		changes.initial = append(changes.initial, event)
		if !inStock {
			return
		}
	} else {
		previous = old
		if inStock {
			changes.available = append(changes.available, event)
		} else {
			changeType = "unavailable"
			changes.unavailable = append(changes.unavailable, event)
		}
	}
	if inStock && target && sub.AutoOrder && (seen || changes.orderInitial) {
		changes.orders = append(changes.orders, map[string]interface{}{"name": name, "code": code, "os": family})
	}
	sub.History = append(sub.History, map[string]interface{}{
		"timestamp": time.Now().Format(time.RFC3339Nano), "datacenter": name, "datacenterCode": code,
		"os": family, "status": status, "changeType": changeType, "oldStatus": previous,
	})
}
