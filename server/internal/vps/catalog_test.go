package vps

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestDecodeModelsProductSpecs(t *testing.T) {
	const catalog = `{
		"plans": [
			{"planCode":"vps-2027-model2.LZ-eu","product":"vps-2027-model2-lz-resell","blobs":{"tags":["order-funnel:show"]}},
			{"planCode":"vps-2027-model1","product":"vps-2027-model1","blobs":{"tags":["order-funnel:show"]}},
			{"planCode":"retired","product":"vps-2027-model1"}
		],
		"products": [
			{"name":"vps-2027-model1","blobs":{"technical":{"cpu":{"cores":2},"memory":{"size":4}}}},
			{"name":"vps-2027-model2-lz-resell","blobs":{"technical":{"cpu":{"cores":4},"memory":{"size":8}}}}
		]
	}`
	models, err := decodeModels(strings.NewReader(catalog), "US")
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].VCPU != 2 || models[0].MemoryGB != 4 || models[1].VCPU != 4 || models[1].MemoryGB != 8 {
		t.Fatalf("unexpected models: %+v", models)
	}
}

func TestDecodeModelsMissingSpecs(t *testing.T) {
	const catalog = `{
		"plans": [
			{"planCode":"a","product":"unknown","blobs":{"tags":["order-funnel:show"]}},
			{"planCode":"b","product":"bad","blobs":{"tags":["order-funnel:show"]}},
			{"planCode":"c","product":"partial","blobs":{"tags":["order-funnel:show"]}}
		],
		"products": [
			{"name":"bad","blobs":{"technical":{"cpu":"unknown"}}},
			{"name":"partial","blobs":{"technical":{"memory":{"size":12}}}}
		]
	}`
	models, err := decodeModels(strings.NewReader(catalog), "US")
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(models)
	if err != nil || len(models) != 3 || strings.Contains(string(b), `"vcpu"`) || strings.Count(string(b), `"memoryGB"`) != 1 || models[2].MemoryGB != 12 {
		t.Fatalf("unexpected models: %s, %v", b, err)
	}
}
