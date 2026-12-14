package main

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"regexp"
	"strconv"

	"github.com/ovh-buy/server/internal/httpencoding"
)

// 只对 Vite 默认的带内容哈希的文件设置长期缓存，入口 HTML 仍需每次检查更新。
var viteAsset = regexp.MustCompile(`^assets/[^/]+-[A-Za-z0-9_-]{8}\.(js|css)$`)

func serveViteAsset(w http.ResponseWriter, r *http.Request, dist fs.FS, name string) {
	h := w.Header()
	h.Add("Vary", "Accept-Encoding")
	h.Set("Content-Type", mime.TypeByExtension(path.Ext(name)))
	// Range 的字节偏移沿用原始文件。
	if r.Header.Get("Range") == "" {
		for _, enc := range httpencoding.Accepted(r.Header.Values("Accept-Encoding")) {
			compressed := name + "." + enc
			if enc == "gzip" {
				compressed = name + ".gz"
			}
			if info, err := fs.Stat(dist, compressed); err == nil && info.Mode().IsRegular() {
				h.Set("Content-Encoding", enc)
				h.Set("Content-Length", strconv.FormatInt(info.Size(), 10))
				name = compressed
				break
			}
		}
	}
	h.Set("Cache-Control", "public, max-age=31536000, immutable")
	http.ServeFileFS(w, r, dist, name)
}
