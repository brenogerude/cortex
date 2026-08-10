// TEMP_WARN_C and TEMP_BAD_C are where a CPU (or SoC) temperature turns warm
// and hot. The resources card prints them, so the tones and the legend agree.
export const TEMP_WARN_C = 60
export const TEMP_BAD_C = 75

// tempTone maps a CPU temperature (deg C) to a status tone.
export function tempTone(c: number): "ok" | "warn" | "bad" {
  if (c >= TEMP_BAD_C) return "bad"
  if (c >= TEMP_WARN_C) return "warn"
  return "ok"
}
