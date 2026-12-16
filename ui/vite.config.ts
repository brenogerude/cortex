import path from "node:path"
import { defineConfig, loadEnv } from "vite"
import react from "@vitejs/plugin-react"
import tailwindcss from "@tailwindcss/vite"

// https://vite.dev/config/
export default defineConfig(({ mode }) => {
  // Read the SHARED root .env (one dir up). Only SKIP_AUTH crosses into the
  // client bundle - never expose the whole env, which may hold secrets.
  const env = loadEnv(mode, path.resolve(__dirname, ".."), "")
  const skipAuth = env.SKIP_AUTH === "true" || env.SKIP_AUTH === "1"
  // Dev proxy target for /api. Defaults to the local API; point it at a deployed
  // host via UI_API_TARGET in the shared .env. changeOrigin rewrites the Host so
  // a remote vhost/cookie resolves; secure:false tolerates a self-signed cert.
  const apiTarget = env.UI_API_TARGET || "http://127.0.0.1:8080"
  return {
    plugins: [react(), tailwindcss()],
    resolve: {
      alias: {
        "@": path.resolve(__dirname, "./src"),
      },
    },
    define: { __SKIP_AUTH__: JSON.stringify(skipAuth) },
    // happy-dom over jsdom on purpose: component tests need a DOM, and this is
    // roughly a tenth the dependency weight. `__SKIP_AUTH__` is defined above,
    // so tests see it too.
    // A stylesheet is emptied in tests; index.css is kept, for its colors.
    test: { environment: "happy-dom", globals: true, css: { include: [/index\.css/] } },
    server: {
      // Declared, not incidental: the port is half of a fixed pair with the API
      // proxy target. strictPort makes a busy 5173 a loud failure instead of a
      // silent slide to 5174, where the UI runs on a port nobody is looking at.
      port: 5173,
      strictPort: true,
      proxy: {
        "/api": { target: apiTarget, changeOrigin: true, secure: false, ws: true, rewriteWsOrigin: true },
      },
    },
  }
})
