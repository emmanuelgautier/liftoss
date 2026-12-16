// SPDX-License-Identifier: AGPL-3.0-only

const full = new Intl.NumberFormat('en')

// formatCompact rounds down (29,954 → "29.9K"), like the badges: a
// headline number is never rounded up past what was measured.
export function formatCompact(n: number | null | undefined): string {
  if (n === null || n === undefined) return '—'
  const abs = Math.abs(n)
  for (const [div, suffix] of [[1e9, 'B'], [1e6, 'M'], [1e3, 'K']] as const) {
    if (abs >= div) {
      const v = n / div
      const s = v >= 100 ? String(Math.trunc(v)) : String(Math.trunc(v * 10) / 10)
      return s + suffix
    }
  }
  return full.format(n)
}

export function formatNumber(n: number | null | undefined): string {
  return n === null || n === undefined ? '—' : full.format(n)
}

export function formatDate(iso: string | null | undefined): string {
  if (!iso) return '—'
  return new Date(iso).toLocaleDateString(undefined, { year: 'numeric', month: 'short', day: 'numeric' })
}

export function formatRelative(iso: string | null | undefined): string {
  if (!iso) return 'never'
  const s = (Date.now() - new Date(iso).getTime()) / 1000
  if (s < 60) return 'just now'
  if (s < 3600) return `${Math.round(s / 60)} min ago`
  if (s < 86400) return `${Math.round(s / 3600)} h ago`
  return `${Math.round(s / 86400)} d ago`
}

export const registryLabel: Record<string, string> = {
  github: 'GitHub',
  npm: 'npm',
  pypi: 'PyPI',
  dockerhub: 'Docker Hub',
  go: 'Go modules',
  ghcr: 'GHCR',
  homebrew: 'Homebrew',
  crates: 'crates.io',
  snapcraft: 'Snapcraft',
  chocolatey: 'Chocolatey',
  nuget: 'NuGet',
  winget: 'winget',
  scoop: 'Scoop',
  mcp: 'MCP Registry',
  githubmcp: 'GitHub MCP Registry',
  smithery: 'Smithery',
}
