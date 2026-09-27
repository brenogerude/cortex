// MOUNT_NAME_RE mirrors the backend: one folder directly under /mnt/, no slashes.
export const MOUNT_NAME_RE = /^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$/

// managedPath: only folders directly under /mnt/ get actions; anything else
// (/, /boot, /home) is shown read-only.
export function managedPath(path: string): boolean {
  const rest = path.startsWith("/mnt/") ? path.slice(5) : ""
  return rest !== "" && !rest.includes("/")
}
