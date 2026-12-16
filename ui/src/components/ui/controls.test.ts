import { describe, expect, it } from "vitest"

// Inputs, buttons and drop-downs get their height from --control (index.css).
// One height set at a call site is enough to break the line it sits on.
const sources = import.meta.glob<string>("/src/components/**/*.tsx", { query: "?raw", import: "default", eager: true })
const files = Object.entries(sources).filter(([path]) => !/\.test\.tsx$|login-form|\/\._/.test(path))

describe("control height", () => {
  const testCases = [
    { given: "a Button, Input or Select", then: "none sets its own height", pattern: /<(Button|Input|Select)\b[^<]*?className="[^"]*\bh-\d/g },
    { given: "a drop-down", then: "none is the browser's own", pattern: /<select\b/g },
  ]
  it.each(testCases)("GIVEN $given: WHEN the sources are read -> THEN $then", ({ pattern }) => {
    expect(files.length).toBeGreaterThan(50)
    expect(files.filter(([, text]) => text.match(pattern)).map(([path]) => path)).toEqual([])
  })
})
