# cortex/ui

The Cortex web UI: React 18, Vite, Tailwind v4 and base-ui primitives. It is
built into `api/internal/assets/dist` and embedded in the cortex-core binary;
see the root README for the project as a whole.

## Layout

```
src/
  components/
    atoms/        smallest pieces (badges, glyphs, panels)
    molecules/    composed rows, cards and form parts
    organisms/    pages, dialogs and the cards they hold
    templates/    the app shell and its layouts
    ui/           shadcn-style primitives over base-ui
  hooks/          data hooks: SSE streams, node selection, polling
  lib/            api client, generated types, pure helpers
```

`src/lib/types.ts` is generated from the Go structs (`make types` at the repo
root); never edit it by hand. Every call to the API goes through
`src/lib/api.ts`.

## Commands

| Task | Command |
| --- | --- |
| Dev server (proxies `/api`) | `npm run dev` |
| Tests | `npx vitest run` |
| Typecheck | `npx tsc -b --noEmit` |
| Lint | `npx oxlint src` |
| Build | `npm run build` |

`UI_API_TARGET` in the root `.env` points the dev proxy at a deployed server
instead of the local API.
