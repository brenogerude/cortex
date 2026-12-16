import { clsx, type ClassValue } from "clsx"
import { extendTailwindMerge } from "tailwind-merge"

// h-control and its kin (index.css) are sizes like h-8: the last one wins.
const twMerge = extendTailwindMerge({ extend: { theme: { spacing: ["control"] } } })

export function cn(...inputs: ClassValue[]) {
  return twMerge(clsx(inputs))
}
