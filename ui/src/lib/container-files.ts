// What the file editor of a container says and works out.
import type { ContainerFileOutcome } from "@/lib/types"

export const fileName = (path: string) => path.slice(path.lastIndexOf("/") + 1)
export const folderOf = (path: string) => path.slice(0, path.lastIndexOf("/")) || "/"
export const joinPath = (folder: string, name: string) => `${folder === "/" ? "" : folder}/${name}`

// nameProblem says why name cannot be a file's, "" when it can.
export function nameProblem(name: string): string {
  if (name.includes("/")) return "A name has no slash. Open the folder first."
  return name === "." || name === ".." ? "This name is taken by the system." : ""
}

// outcomeText words what came of applying a file that did not go well.
export function outcomeText(o: ContainerFileOutcome, container: string): { title: string; body: string } {
  if (o.state === "refused") return { title: `${container} does not accept this file`, body: "Nothing was restarted, and the file on the server is as it was." }
  if (o.state === "undone") return { title: `${container} did not stay up with this file`, body: "The old file is back, and it runs with that." }
  if (o.back) return { title: `${container} does not stay up`, body: "The old file is back, but it does not stay up with that either." }
  return { title: `${container} does not stay up`, body: "It did not run before either, so your file was kept." }
}

// problemIn finds the line of path that a program complains about, as nginx
// writes it: "... in /etc/nginx/nginx.conf:12".
export function problemIn(said: string | undefined, path: string): { line: number; text: string } | undefined {
  for (const l of (said ?? "").split("\n")) {
    const m = / in (\/\S+):(\d+)\s*$/.exec(l)
    if (m && m[1] === path && Number(m[2]) > 0) return { line: Number(m[2]), text: l.slice(0, m.index).replace(/^.*\[\w+\]\s*/, "") }
  }
  return undefined
}
