import type { CSSProperties } from 'react'

type FilmTone = {
  bg: string
  fg: string
  border: string
}

// Six photographic film tones for deterministic user monogram avatars.
const FILM_TONES: FilmTone[] = [
  { bg: 'rgba(29, 78, 216, 0.14)', fg: '#1D4ED8', border: 'rgba(29, 78, 216, 0.28)' },
  { bg: 'rgba(5, 150, 105, 0.14)', fg: '#059669', border: 'rgba(5, 150, 105, 0.28)' },
  { bg: 'rgba(217, 119, 6, 0.15)', fg: '#B45309', border: 'rgba(217, 119, 6, 0.30)' },
  { bg: 'rgba(124, 58, 237, 0.14)', fg: '#6D28D9', border: 'rgba(124, 58, 237, 0.28)' },
  { bg: 'rgba(225, 29, 72, 0.13)', fg: '#BE123C', border: 'rgba(225, 29, 72, 0.26)' },
  { bg: 'rgba(13, 148, 136, 0.14)', fg: '#0F766E', border: 'rgba(13, 148, 136, 0.28)' },
]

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
  let hash = 0
  for (let i = 0; i < seed.length; i++) {
    hash = (hash * 31 + seed.charCodeAt(i)) >>> 0
  }
  const tone = FILM_TONES[hash % FILM_TONES.length]
  return {
    backgroundColor: tone.bg,
    color: tone.fg,
    borderColor: tone.border,
  }
}
