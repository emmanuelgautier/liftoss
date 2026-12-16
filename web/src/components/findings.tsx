// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { Check, CircleAlert, CircleX, Copy, Info } from 'lucide-react'
import { useState } from 'react'
import { Button } from '@/components/ui/button'
import { api, unwrap } from '@/lib/api'

export const severityOrder: Record<string, number> = { critical: 0, high: 1, medium: 2, low: 3, info: 4 }

export function bySeverity<T extends { severity: string }>(a: T, b: T): number {
  return (severityOrder[a.severity] ?? 9) - (severityOrder[b.severity] ?? 9)
}

export function SeverityIcon({ severity }: { severity: string }) {
  if (severity === 'high' || severity === 'critical') return <CircleX className="size-4 shrink-0 text-destructive" aria-label={severity} />
  if (severity === 'medium') return <CircleAlert className="size-4 shrink-0 text-amber-600" aria-label="medium" />
  return <Info className="size-4 shrink-0 text-muted-foreground" aria-label={severity} />
}

// useFindingStatus dismisses or reopens a finding and refreshes the list.
export function useFindingStatus(workspace: string, project: string, category: 'lint' | 'security') {
  const qc = useQueryClient()
  return useMutation({
    mutationFn: async ({ id, status }: { id: number; status: 'open' | 'dismissed' }) =>
      unwrap(await api.PATCH('/api/v1/projects/{project}/findings/{id}', { params: { path: { project, id } }, body: { status } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['findings', workspace, project, category] }),
  })
}

// CopyBlock shows a multi-line snippet with a copy button.
export function CopyBlock({ text, label }: { text: string; label: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="relative">
      <pre className="overflow-x-auto rounded-md bg-muted p-3 pr-12 text-xs leading-relaxed">{text}</pre>
      <Button
        type="button"
        variant="ghost"
        size="icon"
        className="absolute top-1 right-1"
        aria-label={`Copy ${label}`}
        onClick={() =>
          void navigator.clipboard.writeText(text).then(() => {
            setCopied(true)
            setTimeout(() => setCopied(false), 1500)
          })
        }
      >
        {copied ? <Check /> : <Copy />}
      </Button>
    </div>
  )
}
