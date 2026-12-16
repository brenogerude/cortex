import { act, fireEvent, render, screen, waitFor, within } from "@testing-library/react"
import { beforeEach, describe, expect, it, vi } from "vitest"

import type { AccountGroup, AccountsData, AccountUser } from "@/lib/types"

const api = vi.hoisted(() => {
  class AccountsError extends Error {
    data?: unknown
    constructor(m: string, d?: unknown) {
      super(m)
      this.data = d
    }
  }
  const names = ["getAccounts", "createUser", "changeUser", "deleteUser", "setUserPassword", "lockUserPassword", "setUserSSH", "addUserKeys", "removeUserKey", "confirmSSH", "revertSSH", "createGroup", "setGroupMembers", "deleteGroup"]
  return { AccountsError, ...(Object.fromEntries(names.map((n) => [n, vi.fn()])) as Record<string, ReturnType<typeof vi.fn>>) }
})
vi.mock("@/lib/api", () => api)
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { pickOption } from "@/lib/pick-option"

import { AccountsPage } from "./accounts-page"

const fns = api as unknown as Record<string, ReturnType<typeof vi.fn>>

const user = (over: Partial<AccountUser>): AccountUser => ({
  name: "x", uid: 1000, fullName: "", home: "/home/x", shell: "/bin/bash", primaryGroup: "x", groups: ["x"], password: "set", disabled: false, admin: false,
  sudoNoPassword: false, cortex: false, ssh: "password", keys: [], keysError: "", samba: false, sambaStale: false, system: false, protected: "", self: false, ...over,
})
const group = (over: Partial<AccountGroup>): AccountGroup => ({ name: "x", gid: 1000, members: [], primary: [], system: false, note: "", protected: "", ...over })
const key = { type: "ssh-ed25519", bits: 256, comment: "bob@desk", fingerprint: "SHA256:abc", restricted: false }

const data: AccountsData = {
  users: [
    user({ name: "root", uid: 0, admin: true, ssh: "key", primaryGroup: "root", groups: ["root"] }),
    user({ name: "ana", admin: true, cortex: true, self: true, primaryGroup: "ana", groups: ["ana", "cortex", "sudo"] }),
    user({ name: "bob", uid: 1002, ssh: "key", keys: [key], primaryGroup: "bob", groups: ["bob", "media"], samba: true }),
    user({ name: "daemon", uid: 1, system: true, ssh: "off", protected: "it belongs to a package" }),
  ],
  groups: [group({ name: "cortex", members: ["ana"], note: "Signs in.", protected: "it says who signs in to Cortex" }), group({ name: "media", members: ["bob"] }), group({ name: "sudo", gid: 27, members: ["ana"], system: true, note: "Root.", protected: "it says who is an administrator" })],
  shells: ["/bin/bash", "/usr/sbin/nologin"], adminGroup: "sudo", loginGroup: "cortex", ssh: { installed: true, managed: true, foreign: "" }, samba: true,
}

async function openUser(name: string) {
  render(<AccountsPage />)
  fireEvent.click(await screen.findByRole("button", { name: `Show details of ${name}` }))
  return screen.findByTestId("user-details")
}

describe("AccountsPage", () => {
  beforeEach(() => {
    for (const f of Object.values(fns)) if ("mockReset" in f) f.mockReset().mockResolvedValue(data)
  })

  it("GIVEN bob in File Sharing: WHEN his password is changed here -> THEN no second password is offered, and it says both change", async () => {
    const sheet = await openUser("bob")
    expect(sheet.textContent).not.toContain("Samba")
    fireEvent.click(screen.getByRole("button", { name: "Change password" }))
    expect((await screen.findByTestId("user-password")).textContent).toContain("File Sharing takes the new one too")
  })

  it("GIVEN the accounts: WHEN loaded -> THEN people show, packages' ones wait in their own view", async () => {
    render(<AccountsPage />)
    expect((await screen.findAllByTestId("user-row")).map((r) => r.textContent)).toHaveLength(3)
    fireEvent.click(screen.getByRole("button", { name: /^System users/ }))
    expect(screen.getByTestId("user-row").textContent).toContain("daemon")
    fireEvent.click(screen.getByRole("button", { name: /^Groups/ }))
    expect(screen.getAllByTestId("group-row")).toHaveLength(3)
    expect(screen.getByRole("button", { name: "New group" })).toBeTruthy()
  })

  const asks: { when: string; act: () => void | Promise<void>; button: string; call: string; args: unknown[] }[] = [
    { when: "made an administrator", act: () => void fireEvent.click(screen.getByRole("switch", { name: "Administrator" })), button: "Make administrator", call: "changeUser", args: ["bob", { groups: ["media", "sudo"] }] },
    { when: "let into Cortex", act: () => void fireEvent.click(screen.getByRole("switch", { name: "Signs in to Cortex" })), button: "Allow", call: "changeUser", args: ["bob", { groups: ["media", "cortex"] }] },
    { when: "kept out of SSH", act: () => pickOption(screen.getByRole("combobox", { name: "SSH access" }), "No access"), button: "Apply", call: "setUserSSH", args: ["bob", "off"] },
    { when: "left without its key", act: () => void fireEvent.click(screen.getByRole("button", { name: "Remove key bob@desk" })), button: "Remove key", call: "removeUserKey", args: ["bob", "SHA256:abc"] },
    { when: "disabled", act: () => void fireEvent.click(screen.getByRole("button", { name: "Disable bob" })), button: "Disable", call: "changeUser", args: ["bob", { disabled: true }] },
    { when: "locked", act: () => void fireEvent.click(screen.getByRole("button", { name: "Lock" })), button: "Lock", call: "lockUserPassword", args: ["bob", true] },
  ]
  it.each(asks)("GIVEN bob: WHEN $when -> THEN it asks first, then calls the server", async ({ act, button, call, args }) => {
    await openUser("bob")
    await act()
    const box = await screen.findByTestId("account-confirm")
    expect(fns[call]).not.toHaveBeenCalled()
    fireEvent.click(within(box).getByRole("button", { name: button }))
    await waitFor(() => expect(fns[call]).toHaveBeenCalledWith(...args))
    await waitFor(() => expect(screen.queryByTestId("account-confirm")).toBeNull())
  })

  it("GIVEN your own account: WHEN opened -> THEN nothing there can lock you out", async () => {
    const sheet = within(await openUser("ana"))
    expect(sheet.queryByTestId("user-danger")).toBeNull()
    expect(sheet.queryByRole("button", { name: "Lock" })).toBeNull()
    expect((sheet.getByRole("switch", { name: "Signs in to Cortex" }) as HTMLButtonElement).disabled).toBe(true)
  })

  it("GIVEN a .pub file: WHEN chosen -> THEN its key is sent; a private one never is", async () => {
    await openUser("bob")
    fireEvent.click(screen.getByRole("button", { name: "Add a key" }))
    const box = within(await screen.findByTestId("user-keys"))
    const send = box.getByRole("button", { name: "Add key" }) as HTMLButtonElement
    fireEvent.change(box.getByLabelText("Public key file"), { target: { files: [new File(["-----BEGIN OPENSSH PRIVATE KEY-----"], "id")] } })
    expect((await box.findByRole("alert")).textContent).toContain("private key")
    expect(send.disabled).toBe(true)
    fireEvent.change(box.getByLabelText("Public key file"), { target: { files: [new File(["ssh-ed25519 AAAA new@pc\n"], "id.pub")] } })
    await waitFor(() => expect(send.disabled).toBe(false))
    fireEvent.click(send)
    await waitFor(() => expect(fns.addUserKeys).toHaveBeenCalledWith("bob", "ssh-ed25519 AAAA new@pc"))
  })

  it("GIVEN a new user: WHEN let into Cortex with no password -> THEN it waits for one", async () => {
    render(<AccountsPage />)
    await screen.findAllByTestId("user-row")
    fireEvent.click(screen.getByRole("button", { name: "New user" }))
    const box = within(await screen.findByTestId("user-create"))
    const create = box.getByRole("button", { name: "Create user" }) as HTMLButtonElement
    fireEvent.change(box.getByLabelText("User name"), { target: { value: "carl" } })
    expect(create.disabled).toBe(false)
    fireEvent.click(box.getByRole("switch", { name: "Signs in to Cortex" }))
    expect(create.disabled).toBe(true)
    fireEvent.change(box.getByLabelText("Password"), { target: { value: "long enough" } })
    fireEvent.click(create)
    await waitFor(() => expect(fns.createUser).toHaveBeenCalledWith({ name: "carl", fullName: "", shell: "/bin/bash", groups: ["cortex"], password: "long enough", ssh: "off", keys: "" }))
  })

  it("GIVEN the server refuses: WHEN removing bob -> THEN the dialog stays with the reason", async () => {
    fns.deleteUser.mockRejectedValue(new api.AccountsError("userdel: user bob is currently used by process 812", data))
    await openUser("bob")
    fireEvent.click(screen.getByRole("button", { name: "Remove bob" }))
    const box = within(await screen.findByTestId("user-delete"))
    fireEvent.click(box.getByRole("switch", { name: /home folder/ }))
    fireEvent.click(box.getByRole("button", { name: "Remove user and files" }))
    expect((await box.findByRole("alert")).textContent).toContain("process 812")
    expect(fns.deleteUser).toHaveBeenCalledWith("bob", true)
  })

  it("GIVEN a waiting SSH change: WHEN shown -> THEN Keep confirms it and everything else waits", async () => {
    fns.getAccounts.mockResolvedValue({ ...data, ssh: { ...data.ssh, pending: { summary: "bob has no SSH access", deadline: new Date(Date.now() + 60000).toISOString() } } })
    await act(async () => void render(<AccountsPage />))
    const banner = within(await screen.findByTestId("pending-banner"))
    expect((screen.getByRole("button", { name: "New user" }) as HTMLButtonElement).disabled).toBe(true)
    fireEvent.click(banner.getByRole("button", { name: "Keep" }))
    await waitFor(() => expect(fns.confirmSSH).toHaveBeenCalled())
    await waitFor(() => expect(screen.queryByTestId("pending-banner")).toBeNull())
  })

  it("GIVEN a group: WHEN its members change -> THEN the whole list is sent", async () => {
    render(<AccountsPage />)
    await screen.findAllByTestId("user-row")
    fireEvent.click(screen.getByRole("button", { name: /^Groups/ }))
    fireEvent.click(screen.getByRole("button", { name: "Show details of group media" }))
    fireEvent.click(await screen.findByRole("button", { name: "Change members" }))
    const box = within(await screen.findByTestId("group-members"))
    fireEvent.click(box.getByRole("checkbox", { name: "ana" }))
    fireEvent.click(box.getByRole("button", { name: "Save members" }))
    await waitFor(() => expect(fns.setGroupMembers).toHaveBeenCalledWith("media", ["bob", "ana"]))
  })
})
