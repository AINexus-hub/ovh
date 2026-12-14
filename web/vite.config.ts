import { defineConfig, loadEnv } from "vite";
import react from "@vitejs/plugin-react-swc";
import { TanStackRouterVite } from "@tanstack/router-plugin/vite";
import path from "path";
import { brotliCompressSync, constants, gzipSync } from "node:zlib";

/**
 * Vite 配置：
 * - dev server 监听 19997，开发期把 /api 反代到 Go backend (19998)
 * - TanStack Router 文件路由插件自动生成 routeTree.gen.ts
 * - @ 路径别名指向 src
 */
export default defineConfig(({ mode }) => {
  // loadEnv 会把 .env.development.local(gitignore)里的变量读进来;
  // vite.config 的 process.env 不自动加载 env 文件,必须显式 loadEnv
  const env = loadEnv(mode, __dirname, "");
  return {
  server: {
    port: 19997,
    host: true,
    proxy: {
      "/api": {
        // 开发代理目标可被 VITE_API_PROXY_TARGET 覆盖(值放 .env.development.local,gitignore,不进仓库)
        target: env.VITE_API_PROXY_TARGET || "http://localhost:19998",
        changeOrigin: true,
      },
    },
  },
  build: {
    // 直接输出到 server/web，配合 server/webembed_ui.go 的 //go:embed
    // 让 `go build -tags ui` 自动把整个前端打进二进制
    outDir: path.resolve(__dirname, "../server/web"),
    emptyOutDir: true,
  },
  plugins: [
    TanStackRouterVite({
      routesDirectory: "./src/routes",
      generatedRouteTree: "./src/routeTree.gen.ts",
      autoCodeSplitting: true,
    }),
    react(),
    {
      // 编译时生成压缩副本，随原文件一起嵌入 Go，线上请求无需实时压缩。
      name: "precompress-ui",
      apply: "build",
      generateBundle: {
        order: "post",
        handler(_, bundle) {
          for (const entry of Object.values(bundle)) {
            const { fileName } = entry;
            if (!/^assets\/.*\.(js|css)$/.test(fileName)) continue;
            const data = Buffer.from(entry.type === "chunk" ? entry.code : entry.source);
            if (data.length < 1024) continue;
            const br = brotliCompressSync(data, {
              params: { [constants.BROTLI_PARAM_QUALITY]: 9 },
            });
            this.emitFile({ type: "asset", fileName: fileName + ".br", source: br });
            this.emitFile({ type: "asset", fileName: fileName + ".gz", source: gzipSync(data, { level: 9 }) });
          }
        },
      },
    },
  ],
  resolve: {
    alias: {
      "@": path.resolve(__dirname, "./src"),
    },
  },
  };
});
