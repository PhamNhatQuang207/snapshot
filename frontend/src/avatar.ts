import type { CSSProperties } from 'react'

type CinemaTone = {
  bg: string
  fg: string
  border: string
}

const AVATAR_TONES: CinemaTone[] = [
  { bg: 'rgba(255, 90, 54, 0.18)', fg: '#FF8A70', border: 'rgba(255, 90, 54, 0.38)' },
  { bg: 'rgba(56, 189, 248, 0.16)', fg: '#7DD3FC', border: 'rgba(56, 189, 248, 0.36)' },
  { bg: 'rgba(245, 158, 11, 0.16)', fg: '#FCD34D', border: 'rgba(245, 158, 11, 0.35)' },
  { bg: 'rgba(52, 211, 153, 0.16)', fg: '#6EE7B7', border: 'rgba(52, 211, 153, 0.34)' },
  { bg: 'rgba(167, 139, 250, 0.18)', fg: '#C4B5FD', border: 'rgba(167, 139, 250, 0.36)' },
  { bg: 'rgba(244, 114, 182, 0.16)', fg: '#F9A8D4', border: 'rgba(244, 114, 182, 0.34)' },
]

// Atmospheric dark stage backdrops per author so each frame carries distinct presence
// until photo uploads arrive in the next milestone.
const STAGE_BACKDROPS = [
  'radial-gradient(110% 85% at 18% 12%, rgba(56, 189, 248, 0.16) 0%, rgba(22, 25, 34, 0.96) 58%, #101218 100%)',
  'radial-gradient(110% 85% at 82% 14%, rgba(255, 90, 54, 0.18) 0%, rgba(24, 21, 30, 0.96) 56%, #101117 100%)',
  'radial-gradient(110% 85% at 22% 16%, rgba(52, 211, 153, 0.13) 0%, rgba(19, 27, 29, 0.96) 58%, #0F1216 100%)',
  'radial-gradient(110% 85% at 78% 18%, rgba(245, 158, 11, 0.14) 0%, rgba(25, 24, 26, 0.96) 58%, #101116 100%)',
  'radial-gradient(110% 85% at 26% 12%, rgba(167, 139, 250, 0.15) 0%, rgba(23, 23, 34, 0.96) 58%, #101218 100%)',
  'radial-gradient(110% 85% at 75% 15%, rgba(148, 163, 184, 0.14) 0%, rgba(22, 26, 35, 0.96) 58%, #0F1117 100%)',
]

function hashSeed(seed: string): number {
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) >>> 0
  }
  return hash
}

export function getInitials(label: string): string {
  const cleaned = label.replace(/^@+/, '').trim()
  if (!cleaned) return 'SN'
  const parts = cleaned.split(/[\s._-]+/).filter(Boolean)
  if (parts.length >= 2) {
    return (parts[0][0] + parts[1][0]).toUpperCase()
  }
  return cleaned.slice(0, 2).toUpperCase()
}

export function getAvatarStyle(seed: string): CSSProperties {
  const tone = AVATAR_TONES[hashSeed(seed) % AVATAR_TONES.length]
  return {
    backgroundColor: tone.bg,
    color: tone.fg,
    borderColor: tone.border,
  }
}

export function getStageBackdrop(seed: string): string {
  return STAGE_BACKDROPS[hashSeed(seed) % STAGE_BACKDROPS.length]
}
