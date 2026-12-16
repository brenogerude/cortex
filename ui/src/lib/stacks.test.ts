import { describe, expect, it } from "vitest"

import { addEnvRow, envRows, removeEnvRow, setEnvRow } from "./stacks"

const FILE = "# database\nDB=a=b\n\nexport TZ=UTC\nnot a line\n"

describe(".env as rows", () => {
  it.each([
    ["a file with comments", "read", () => envRows(FILE).map((r) => `${r.line}:${r.name}=${r.value}`), ["1:DB=a=b", "3:TZ=UTC"]],
    ["one line", "changed", () => setEnvRow(FILE, 3, "TZ", "CET"), "# database\nDB=a=b\n\nTZ=CET\nnot a line\n"],
    ["one line", "removed", () => removeEnvRow(FILE, 1), "# database\n\nexport TZ=UTC\nnot a line\n"],
    ["no line end", "added to", () => addEnvRow("A=1", "B", "2"), "A=1\nB=2\n"],
    ["an empty file", "added to", () => addEnvRow("", "B", "2"), "B=2\n"],
  ])("GIVEN %s: WHEN %s -> THEN the rest stays", (_g, _w, run, want) => {
    expect(run()).toEqual(want)
  })
})
