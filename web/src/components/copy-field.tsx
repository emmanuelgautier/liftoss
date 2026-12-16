// SPDX-License-Identifier: AGPL-3.0-only
import { BadgeCheck, Copy } from 'lucide-react'
import { useState } from 'react'
import { Button } from './ui/button'
import { Input } from './ui/input'

// CopyField is a one-line read-only value with a copy button.
export function CopyField({ value, label }: { value: string; label: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="flex items-center gap-2">
      <Input readOnly value={value} className="font-mono text-xs" aria-label={label} onFocus={(e) => e.target.select()} />
      <Button
        variant="outline"
        size="icon"
        aria-label={`Copy ${label}`}
        onClick={() => {
          void navigator.clipboard.writeText(value).then(() => {
            setCopied(true)
            setTimeout(() => setCopied(false), 1500)
          })
        }}
      >
        {copied ? <BadgeCheck /> : <Copy />}
      </Button>
    </div>
  )
}
