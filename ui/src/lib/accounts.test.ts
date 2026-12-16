import { describe, expect, it } from "vitest"

import { choosableGroups, groupsOf, keyProblem, readKeyFiles, usersOf } from "./accounts"
import type { AccountGroup, AccountsData, AccountUser } from "./types"

const user = (over: Partial<AccountUser>): AccountUser => ({
  name: "x", uid: 1000, fullName: "", home: "/home/x", shell: "/bin/bash", primaryGroup: over.name ?? "x", groups: [over.name ?? "x"], password: "set",
  disabled: false, admin: false, sudoNoPassword: false, cortex: false, ssh: "password", keys: [], keysError: "", samba: false, sambaStale: false, system: false, protected: "", self: false, ...over,
})
const group = (over: Partial<AccountGroup>): AccountGroup => ({ name: "x", gid: 1000, members: [], primary: [], system: false, note: "", protected: "", ...over })

const data: AccountsData = {
  users: [user({ name: "root", uid: 0 }), user({ name: "daemon", uid: 1, system: true, protected: "it belongs to a package" }), user({ name: "ana", fullName: "Ana Souza" }), user({ name: "cortex", uid: 1001, protected: "Cortex itself runs as it" })],
  groups: [group({ name: "ana", primary: ["ana"] }), group({ name: "cortex", primary: ["cortex"], members: ["ana"], note: "signs in" }), group({ name: "docker", system: true, note: "root" }), group({ name: "media" }), group({ name: "video", system: true })],
  shells: [], adminGroup: "sudo", loginGroup: "cortex", ssh: { installed: true, managed: false, foreign: "" }, samba: false,
}

describe("accounts", () => {
  const views = [
    { given: "the people view", got: usersOf(data, "people"), want: ["root", "ana"] },
    { given: "the system view", got: usersOf(data, "system"), want: ["daemon", "cortex"] },
    { given: "a search by full name", got: usersOf(data, "people", "souza"), want: ["ana"] },
    { given: "the groups view", got: groupsOf(data, "groups"), want: ["ana", "cortex", "docker", "media"] },
    { given: "the system groups view", got: groupsOf(data, "system-groups"), want: ["video"] },
    { given: "the groups ana can be put in", got: choosableGroups(data, data.users[2]), want: ["cortex", "docker", "media", "video"] },
  ]
  it.each(views)("GIVEN $given: WHEN listed -> THEN $want", ({ got, want }) => {
    expect(got.map((x) => x.name)).toEqual(want)
  })

  const keys = [
    { given: "a public key", text: "ssh-ed25519 AAAA ana@laptop", want: "" },
    { given: "nothing", text: "", want: "" },
    { given: "a private key", text: "-----BEGIN OPENSSH PRIVATE KEY-----", want: "private key" },
    { given: "a PuTTY key", text: "PuTTY-User-Key-File-3: ssh-ed25519", want: "private key" },
    { given: "a web certificate", text: "-----BEGIN CERTIFICATE-----", want: "not an SSH public key" },
    { given: "a big file", text: `ssh-rsa ${"A".repeat(70000)}`, want: "too big" },
  ]
  it.each(keys)("GIVEN $given: WHEN checked -> THEN the problem is '$want'", ({ text, want }) => {
    const got = keyProblem(text)
    if (want) expect(got).toContain(want)
    else expect(got).toBe("")
  })

  it("GIVEN two files, one private: WHEN read -> THEN nothing is taken and the file is named", async () => {
    const r = await readKeyFiles([new File(["ssh-ed25519 AAAA a@b\n"], "a.pub"), new File(["-----BEGIN OPENSSH PRIVATE KEY-----"], "id_ed25519")])
    expect(r.text).toBe("")
    expect(r.error).toContain("id_ed25519: That is a private key")
  })
})
