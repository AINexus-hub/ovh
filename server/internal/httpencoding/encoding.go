// Package httpencoding negotiates the response encodings supported by the UI and catalog.
package httpencoding

import (
	"mime"
	"strconv"
	"strings"
)

// Accepted 按客户端 q 值选择，权重相同时优先 Brotli。显式 q=0 优先于通配符。
func Accepted(headers []string) []string {
	weights := make(map[string]float64)
	for _, line := range headers {
		for item := range strings.SplitSeq(line, ",") {
			name, params, err := mime.ParseMediaType(item)
			if err != nil {
				continue
			}
			q := 1.0
			if raw, ok := params["q"]; ok {
				q, err = strconv.ParseFloat(raw, 64)
				if err != nil || !(q >= 0 && q <= 1) {
					q = 0
				}
			}
			weights[name] = q
		}
	}
	var encodings []string
	for _, name := range []string{"br", "gzip"} {
		q, ok := weights[name]
		if !ok {
			q = weights["*"]
		}
		if q > 0 && q >= weights["identity"] {
			encodings = append(encodings, name)
			weights[name] = q
		}
	}
	if len(encodings) == 2 && weights["gzip"] > weights["br"] {
		encodings[0], encodings[1] = encodings[1], encodings[0]
	}
	return encodings
}
