// Ranking for the command palette. A query is split into words and every
// word has to match the item somewhere: its name first, then its keywords
// (the protocols, tools and terms its page deals with), then its hint (the
// group). The best field each word hits decides its points, so "smb" finds
// File Services through its keyword while "file" still ranks the page whose
// name starts with it above one that only mentions it.

export interface Searchable {
  name: string
  keywords?: string[]
  hint?: string
}

export interface Hit<T> {
  item: T
  score: number
  // The keyword that matched when the name did not, shown as the reason.
  via?: string
}

const WEIGHT = { name: 100, keyword: 70, hint: 30 } as const

export function normalize(s: string): string {
  return s
    .toLowerCase()
    .normalize("NFD")
    .replace(/\p{M}/gu, "")
    .trim()
}

// matchQuality says how well one query word fits one text, from 1 (the
// whole text) down to 0 (no match). Subsequence ("fsvc" in "file
// services") only counts on names, where typos and shorthand are common.
function matchQuality(text: string, word: string, loose: boolean): number {
  if (text === word) return 1
  if (text.startsWith(word)) return 0.85
  if (text.split(/[^a-z0-9]+/).some((w) => w.startsWith(word))) return 0.7
  if (text.includes(word)) return 0.5
  if (loose && word.length >= 2 && isSubsequence(word, text)) return 0.2
  return 0
}

function isSubsequence(word: string, text: string): boolean {
  let i = 0
  for (const c of text) if (c === word[i]) i++
  return i === word.length
}

// search returns the items every query word matches, best first; ties keep
// the caller's order. An empty query returns every item unranked.
export function search<T extends Searchable>(items: T[], query: string): Hit<T>[] {
  const words = normalize(query).split(/\s+/).filter(Boolean)
  if (words.length === 0) return items.map((item) => ({ item, score: 0 }))

  const hits: (Hit<T> & { order: number })[] = []
  items.forEach((item, order) => {
    const name = normalize(item.name)
    const hint = item.hint ? normalize(item.hint) : ""
    let score = 0
    let via: string | undefined
    for (const word of words) {
      const byName = matchQuality(name, word, true) * WEIGHT.name
      let byKeyword = 0
      let keyword: string | undefined
      for (const k of item.keywords ?? []) {
        const q = matchQuality(normalize(k), word, false) * WEIGHT.keyword
        if (q > byKeyword) {
          byKeyword = q
          keyword = k
        }
      }
      const byHint = hint ? matchQuality(hint, word, false) * WEIGHT.hint : 0
      const best = Math.max(byName, byKeyword, byHint)
      if (best === 0) return
      if (byKeyword === best && byKeyword > byName && !via) via = keyword
      score += best
    }
    hits.push({ item, score, via, order })
  })
  hits.sort((a, b) => b.score - a.score || a.order - b.order)
  return hits.map(({ item, score, via }) => ({ item, score, via }))
}
