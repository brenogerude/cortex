import { SmbSettings } from "@/components/organisms/smb-settings"

// FileServicesPage is the File Sharing section: the Samba service, who may
// enter and its [global] settings. Shares are not configured here: they belong to Shared
// Folders.
export function FileServicesPage() {
  return <SmbSettings />
}
