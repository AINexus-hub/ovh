package catalog

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/ovh-buy/server/internal/numconv"
)

// Products are keyed by name; a plan's product is normally a foreign key, not an object.
func productCPU(product map[string]interface{}) (name string, cores, threads int64) {
	blobs, _ := product["blobs"].(map[string]interface{})
	technical, _ := blobs["technical"].(map[string]interface{})
	server, _ := technical["server"].(map[string]interface{})
	switch cpu := server["cpu"].(type) {
	case map[string]interface{}:
		// OVH 的 cores 和 threads 是每颗处理器的规格，列表展示整机总数。
		count, _ := numconv.ToInt64(cpu["number"])
		count = max(1, count)
		cores, _ = numconv.ToInt64(cpu["cores"])
		threads, _ = numconv.ToInt64(cpu["threads"])
		cores = max(0, cores) * count
		threads = max(0, threads) * count
		model := strings.TrimSpace(getString(cpu, "model", ""))
		if model != "" && !strings.EqualFold(model, "N/A") {
			brand := strings.TrimSpace(getString(cpu, "brand", ""))
			if brand != "" && !strings.EqualFold(model, brand) && !strings.HasPrefix(strings.ToLower(model), strings.ToLower(brand)+" ") {
				model = brand + " " + model
			}
			if count > 1 {
				model = fmt.Sprintf("%dx %s", count, model)
			}
			return model, cores, threads
		}
	case string:
		if cpu = strings.TrimSpace(cpu); cpu != "" && !strings.EqualFold(cpu, "N/A") {
			return cpu, 0, 0
		}
	}
	if cpu := cpuFromText(getString(product, "description", "")); cpu != "" {
		return cpu, cores, threads
	}
	return "N/A", cores, threads
}

var cpuTextStart = regexp.MustCompile(`(?i)\b(?:(?:dual|[2-9]\d*\s*x)\s+)?(?:intel|amd|ampere|arm|xeon|epyc|ryzen)\b|\bi[3579]-\d`)

func cpuFromText(text string) string {
	for _, part := range strings.FieldsFunc(text, func(r rune) bool { return r == '|' || r == ',' || r == ';' || r == '\n' }) {
		if loc := cpuTextStart.FindStringIndex(part); loc != nil {
			return strings.TrimSpace(part[loc[0]:])
		}
	}
	return ""
}
