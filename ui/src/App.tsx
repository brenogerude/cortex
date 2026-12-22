import { useEffect, useState } from "react"
import { Icon, LoadingIcon } from "@/lib/icons"
import { Navigate, Route, Routes } from "react-router-dom"

import { AppShell } from "@/components/templates/app-shell"
import { ControlPanelShell } from "@/components/templates/control-panel-shell"
import { Dashboard } from "@/components/organisms/dashboard"
import { LoginForm } from "@/components/organisms/login-form"
import { FileServicesPage } from "@/components/organisms/file-services-page"
import { KernelPage } from "@/components/organisms/kernel-page"
import { UpdatesPage } from "@/components/organisms/updates-page"
import { DependenciesPage } from "@/components/organisms/dependencies-page"
import { ContainersPage } from "@/components/organisms/containers-page"
import { NodesPage } from "@/components/organisms/nodes-page"
import { FirewallPage } from "@/components/organisms/firewall-page"
import { TopologyPage } from "@/components/organisms/topology-page"
import { NetworkPage } from "@/components/organisms/network-page"
import { SchedulerPage } from "@/components/organisms/scheduler-page"
import { BackupPage } from "@/components/organisms/backup-page"
import { AccountsPage } from "@/components/organisms/accounts-page"
import { ServicesPage } from "@/components/organisms/services-page"
import { SharedFolderPage } from "@/components/organisms/shared-folder-page"
import { StoragePage } from "@/components/organisms/storage-page"
import { DisksPage } from "@/components/organisms/disks-page"
import { SystemHealthPage } from "@/components/organisms/system-health-page"
import { SecurityPage } from "@/components/organisms/security-page"
import { GlobalPalette } from "@/components/organisms/global-palette"
import { TelemetryProvider } from "@/hooks/use-telemetry"
import { useCortex } from "@/hooks/use-cortex"
import { ModulesContext } from "@/hooks/modules-context"
import { fetchServerConfig, skipAuthEnv } from "@/lib/config"

// Boot gates the app on a cross-check between the UI's build-time SKIP_AUTH and
// the API's reported auth mode. A mismatch means the two halves disagree about
// whether login is required, which is a misconfiguration we refuse to run under.
// `unreachable` is deliberately a separate phase: a dead API used to be reported
// as a mismatch with api=false, which sent the reader to fix a .env that was
// correct all along. Cannot-ask and disagrees-with-us are different faults.
type Boot =
  | { phase: "loading" }
  | { phase: "unreachable" }
  | { phase: "mismatch"; ui: boolean; api: boolean }
  | { phase: "ready"; skipAuth: boolean }

function FullScreenLoading() {
  return (
    <div className="flex min-h-svh items-center justify-center text-muted-foreground">
      <Icon icon={LoadingIcon} size={28} className="animate-spin" />
    </div>
  )
}

function FatalScreen({ title, detail }: { title: string; detail: string }) {
  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-2 px-6 text-center">
      <h1 className="text-lg font-medium text-foreground">{title}</h1>
      <p className="max-w-md text-sm text-muted-foreground">{detail}</p>
    </div>
  )
}

export function App() {
  const [boot, setBoot] = useState<Boot>({ phase: "loading" })

  useEffect(() => {
    fetchServerConfig()
      .then((cfg) => {
        if (cfg.skipAuth !== skipAuthEnv) {
          setBoot({ phase: "mismatch", ui: skipAuthEnv, api: cfg.skipAuth })
        } else {
          setBoot({ phase: "ready", skipAuth: cfg.skipAuth })
        }
      })
      .catch(() => setBoot({ phase: "unreachable" }))
  }, [])

  return (
    <AppShell>
      {boot.phase === "loading" ? (
        <FullScreenLoading />
      ) : boot.phase === "unreachable" ? (
        <FatalScreen
          title="API unreachable"
          detail={`No response from ${window.location.origin}/api/config. The API is not running, or the dev proxy cannot reach it - check that it started, then reload. This is not an auth or .env problem.`}
        />
      ) : boot.phase === "mismatch" ? (
        <FatalScreen
          title="Auth mode mismatch"
          detail={`UI SKIP_AUTH=${boot.ui} but API skipAuth=${boot.api}. Align the shared .env and restart.`}
        />
      ) : (
        <AuthedApp skipAuth={boot.skipAuth} />
      )}
    </AppShell>
  )
}

function AuthedApp({ skipAuth }: { skipAuth: boolean }) {
  const { state, telemetry, modules, auth, user, login, logout, refresh } = useCortex()

  if (auth === "loading") return <FullScreenLoading />
  if (auth === "out" && !skipAuth) return <LoginForm onSubmit={login} />

  return (
    <ModulesContext.Provider value={modules}>
    <TelemetryProvider snapshot={telemetry}>
      <Routes>
        <Route
          path="/"
          element={
            <Dashboard state={state} user={user} onRefresh={refresh} onLogout={logout} />
          }
        />
        <Route
          path="/control-panel"
          element={<ControlPanelShell state={state} user={user} onRefresh={refresh} onLogout={logout} />}
        >
          <Route index element={<Navigate to="system-health" replace />} />
          <Route path="system-health" element={<SystemHealthPage />} />
          <Route path="storage" element={<StoragePage />} />
          <Route path="disks" element={<DisksPage />} />
          <Route path="file-services" element={<FileServicesPage />} />
          <Route path="shared-folder" element={<SharedFolderPage />} />
          <Route path="containers" element={<ContainersPage />} />
          <Route path="users" element={<AccountsPage />} />
          <Route path="services" element={<ServicesPage />} />
          <Route path="scheduler" element={<SchedulerPage />} />
          <Route path="backup" element={<BackupPage />} />
          <Route path="network" element={<NetworkPage />} />
          <Route path="updates" element={<UpdatesPage />} />
          <Route path="kernel" element={<KernelPage />} />
          <Route path="dependencies" element={<DependenciesPage />} />
          <Route path="firewall" element={<FirewallPage />} />
          <Route path="topology" element={<TopologyPage />} />
          <Route path="nodes" element={<NodesPage />} />
          <Route
            path="security"
            element={<SecurityPage user={user} onLogoutAll={() => logout(true)} />}
          />
        </Route>
        <Route path="*" element={<Navigate to="/" replace />} />
      </Routes>
      <GlobalPalette />
    </TelemetryProvider>
    </ModulesContext.Provider>
  )
}
