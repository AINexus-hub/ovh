package catalog

import (
	"encoding/json"
	"errors"
)

// PriceView 仅供网页计价。保留原币种、定点整数和计价顺序，不做浮点换算。
func PriceView(raw []byte) ([]byte, error) {
	type entry struct {
		PlanCode      string           `json:"planCode"`
		Pricings      []catalogPricing `json:"pricings"`
		AddonFamilies []struct {
			Name    string   `json:"name"`
			Addons  []string `json:"addons"`
			Default string   `json:"default,omitempty"`
		} `json:"addonFamilies,omitempty"`
	}
	var view struct {
		CatalogID json.RawMessage `json:"catalogId"`
		Locale    json.RawMessage `json:"locale"`
		Plans     []entry         `json:"plans"`
		Addons    []entry         `json:"addons"`
	}
	if err := json.Unmarshal(raw, &view); err != nil {
		return nil, err
	}
	if view.Plans == nil || view.Addons == nil {
		return nil, errors.New("catalog missing plans or addons")
	}
	for _, entries := range [][]entry{view.Plans, view.Addons} {
		for i, item := range entries {
			prices := item.Pricings[:0]
			for _, p := range item.Pricings {
				if p.Mode == "default" && (containsStr(p.Capacities, "installation") || (p.IntervalUnit == "month" && p.Interval == 1)) {
					prices = append(prices, p)
				}
			}
			entries[i].Pricings = prices
		}
	}
	return json.Marshal(view)
}
