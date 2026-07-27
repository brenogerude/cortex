import type { ServerConfig } from "./types"

// skipAuthEnv is the build-time SKIP_AUTH from the shared root .env, injected by
// vite. The app cross-checks it against the API's reported mode.
export const skipAuthEnv: boolean = __SKIP_AUTH__

export async function fetchServerConfig(): Promise<ServerConfig> {
  const res = await fetch("/api/config")
  if (!res.ok) throw new Error(`config: ${res.status}`)
  return (await res.json()) as ServerConfig
}
