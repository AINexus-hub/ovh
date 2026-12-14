package ovh

import (
	"context"
	"net/http"
	"net/url"

	"github.com/ovh-buy/server/internal/types"
	ovhsdk "github.com/ovh/go-ovh/ovh"
)

// GetAvailabilities 读取实时库存。官方 /1.0/dedicated/server.json 三区都把
// GET /dedicated/server/datacenter/availabilities 标为 noAuthentication,
// 不签名可省掉时钟校准与 SHA1,也不占用账户的鉴权调用额度。
func GetAvailabilities(ctx context.Context, client *ovhsdk.Client, planCode string) ([]map[string]interface{}, error) {
	q := url.Values{}
	q.Set("planCode", planCode)
	var variants []map[string]interface{}
	err := client.CallAPIWithContext(ctx, http.MethodGet, "/dedicated/server/datacenter/availabilities?"+q.Encode(), nil, &variants, false)
	return variants, err
}

// ListPlanDatacenters 只供目录预拉。空 planCode 查询整个站点，缺失型号单独补查。
// 保留各配置的机房和顺序，实时监控仍用 GetAvailabilities。
func ListPlanDatacenters(ctx context.Context, client *ovhsdk.Client, planCode string) (map[string][]types.Datacenter, error) {
	var rows []struct {
		PlanCode    string             `json:"planCode"`
		Datacenters []types.Datacenter `json:"datacenters"`
	}
	path := "/dedicated/server/datacenter/availabilities"
	if planCode != "" {
		path += "?planCode=" + url.QueryEscape(planCode)
	}
	if err := client.CallAPIWithContext(ctx, http.MethodGet, path, nil, &rows, false); err != nil {
		return nil, err
	}
	out := make(map[string][]types.Datacenter)
	for _, row := range rows {
		if row.PlanCode == "" {
			row.PlanCode = planCode
		}
		if row.PlanCode == "" || (planCode != "" && row.PlanCode != planCode) {
			continue
		}
		for _, dc := range row.Datacenters {
			if dc.Datacenter == "" {
				continue
			}
			if dc.Availability == "" {
				dc.Availability = "unknown"
			}
			out[row.PlanCode] = append(out[row.PlanCode], dc)
		}
	}
	return out, nil
}
