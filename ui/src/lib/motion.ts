// motion.ts - the ONLY place motion/react is named. Re-exports the animated
// primitives we use under our own names, so a vendor swap is a one-file change.
import { motion } from "motion/react"

// MotionDiv is an animated <div>: accepts layout, initial, animate, and
// transition props from the animation vendor.
export const MotionDiv = motion.div
