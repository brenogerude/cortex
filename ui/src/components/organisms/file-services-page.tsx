import { SmbSettings } from "@/components/organisms/smb-settings"
import { Panel } from "@/components/atoms/panel"

// FileServicesPage is the File Services section: the Samba service and its
// [global] settings. Shares are not configured here: they belong to Shared
// Folders.
export function FileServicesPage() {
  return (
    <Panel>
      <SmbSettings />
    </Panel>
  )
}
