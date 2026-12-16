import { cleanup, fireEvent, render, screen, waitFor } from "@testing-library/react"
import { MemoryRouter } from "react-router-dom"
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest"

import { pickOption } from "@/lib/pick-option"
import type { AccountsData, AccountUser } from "@/lib/types"

const fns = vi.hoisted(() => ({ getAccounts: vi.fn(), addSmbUser: vi.fn(), removeSmbUser: vi.fn() }))
vi.mock("@/lib/api", () => ({ ...fns, AccountsError: class extends Error {} }))
vi.mock("@/lib/toast", () => ({ toast: { success: vi.fn(), error: vi.fn() } }))

import { SmbUsers } from "./smb-users"

const user = (over: Partial<AccountUser>): AccountUser => ({
  name: "ana", uid: 1001, fullName: "", home: "/home/ana", shell: "/bin/bash", primaryGroup: "ana", groups: ["ana"], password: "set", disabled: false, admin: false,
  sudoNoPassword: false, cortex: false, ssh: "off", keys: [], keysError: "", samba: false, sambaStale: false, system: false, protected: "", self: false, ...over,
})
const root = user({ name: "root", uid: 0 })
const ana = user({})
const bob = user({ name: "bob", uid: 1002, samba: true })
const old = user({ name: "old", uid: 1003, samba: true, sambaStale: true })
const keyed = user({ name: "keyed", uid: 1004, password: "none" })
const accounts = (...users: AccountUser[]): AccountsData => ({
  users, groups: [], shells: [], adminGroup: "sudo", loginGroup: "cortex", ssh: { installed: true, managed: true, foreign: "" }, samba: true,
})
const all = accounts(root, ana, bob, old, keyed)

const open = async (d: AccountsData) => {
  fns.getAccounts.mockResolvedValue(d)
  render(<MemoryRouter><SmbUsers reload={0} /></MemoryRouter>)
  await waitFor(() => expect(fns.getAccounts).toHaveBeenCalled())
}
const click = async (name: string) => void fireEvent.click(await screen.findByRole("button", { name }))
const type = (v: string) => void fireEvent.change(screen.getByLabelText("Password"), { target: { value: v } })

describe("SmbUsers", () => {
  beforeEach(() => {
    for (const f of Object.values(fns)) f.mockReset().mockResolvedValue(all)
  })
  afterEach(cleanup)

  it("GIVEN accounts in and out: WHEN shown -> THEN only the ones in are listed, the unsure one marked", async () => {
    await open(all)
    const rows = await screen.findAllByTestId("smb-user-row")
    expect(rows.map((r) => [r.textContent?.includes("bob"), r.textContent?.includes("may differ")])).toEqual([[true, false], [false, true]])
  })

  const saveCases = [
    { when: "added with the current password", act: async () => { await click("Add user"); type("pw") }, button: "Add user", fn: "addSmbUser", args: ["ana", "pw", false] },
    { when: "added with a new password", act: async () => { await click("Add user"); fireEvent.click(screen.getByLabelText("Give it a new password")); type("long enough") }, button: "Add user", fn: "addSmbUser", args: ["ana", "long enough", true] },
    { when: "one with no password is added", act: async () => { await click("Add user"); await pickOption(screen.getByRole("combobox", { name: "User" }), "keyed"); type("long enough") }, button: "Add user", fn: "addSmbUser", args: ["keyed", "long enough", true] },
    { when: "the unsure one is synced", act: async () => { await click("Sync the password of old"); type("pw") }, button: "Sync password", fn: "addSmbUser", args: ["old", "pw", false] },
    { when: "one is removed", act: () => click("Remove bob from File Sharing"), button: "Remove", fn: "removeSmbUser", args: ["bob"] },
  ] as const
  it.each(saveCases)("GIVEN the list: WHEN $when -> THEN the server is asked just that", async ({ act, button, fn, args }) => {
    await open(all)
    await act()
    const buttons = screen.getAllByRole("button", { name: button })
    fireEvent.click(buttons[buttons.length - 1])
    await waitFor(() => expect(fns[fn]).toHaveBeenCalledWith(...args))
  })

  it("GIVEN a wrong password: WHEN the server refuses -> THEN the dialog stays and says why", async () => {
    await open(all)
    fns.addSmbUser.mockRejectedValue(new Error("that is not the password of ana"))
    await click("Add user")
    type("nope")
    const buttons = screen.getAllByRole("button", { name: "Add user" })
    fireEvent.click(buttons[buttons.length - 1])
    expect((await screen.findByRole("alert")).textContent).toContain("not the password of ana")
  })

  it("GIVEN everyone in: WHEN shown -> THEN it points to Users and Groups", async () => {
    await open(accounts(root, bob))
    expect((await screen.findByRole("link", { name: "Users and Groups" })).getAttribute("href")).toContain("/control-panel/users")
  })
})
