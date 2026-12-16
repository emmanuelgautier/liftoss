// SPDX-License-Identifier: AGPL-3.0-only
import { CircleAlert, CircleDashed, CircleHelp } from 'lucide-react'
import type { Schemas } from '@/lib/api'
import { formatCompact, formatNumber } from '@/lib/format'
import { cn } from '@/lib/utils'
import { Badge } from './ui/badge'

type Quality = Schemas['Quality']
type MetricValue = Schemas['MetricValue']

const qualityText: Record<Quality, string> = {
  complete: 'Exact value published by the source.',
  partial: 'Covers less than the label says.',
  estimated: 'Adjusted by liftoss (the source counter went down).',
  unavailable: 'No number exists for this yet.',
}

// QualityBadge is shown next to every number that is not "complete", so a
// partial or missing value is never mistaken for an exact one.
export function QualityBadge({ quality, note }: { quality: Quality; note?: string }) {
  if (quality === 'complete') return null
  const title = [qualityText[quality], note].filter(Boolean).join(' ')
  const Icon = quality === 'unavailable' ? CircleDashed : quality === 'estimated' ? CircleHelp : CircleAlert
  return (
    <Badge variant={quality === 'unavailable' ? 'outline' : 'warning'} title={title}>
      <Icon aria-hidden />
      {quality}
    </Badge>
  )
}

// MetricTile is one number with its label, quality and caveat.
export function MetricTile({ m, large = false }: { m: MetricValue; large?: boolean }) {
  return (
    <div className="flex flex-col gap-1">
      <span className="text-xs text-muted-foreground">{m.label}</span>
      <span
        className={cn('font-semibold tabular-nums', large ? 'text-3xl' : 'text-xl', m.value === null && 'text-muted-foreground')}
        title={m.value === null ? undefined : formatNumber(m.value)}
      >
        {m.value === null ? 'n/a' : formatCompact(m.value)}
      </span>
      <div className="flex min-h-5 flex-wrap items-center gap-1">
        <QualityBadge quality={m.quality} note={m.note} />
        {m.source === 'ecosystems' && <span className="text-xs text-muted-foreground">ecosyste.ms</span>}
        {m.note && m.quality !== 'complete' && <span className="text-xs text-muted-foreground">{m.note}</span>}
      </div>
    </div>
  )
}
