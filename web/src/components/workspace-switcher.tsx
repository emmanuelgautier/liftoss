// SPDX-License-Identifier: AGPL-3.0-only
import { useQuery } from '@tanstack/react-query'
import { useNavigate, useParams } from '@tanstack/react-router'
import { Check, ChevronsUpDown } from 'lucide-react'
import { Button } from '@/components/ui/button'
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from '@/components/ui/dropdown-menu'
import { api, unwrap } from '@/lib/api'

export function WorkspaceSwitcher() {
  const { workspace } = useParams({ from: '/w/$workspace' })
  const navigate = useNavigate()
  const me = useQuery({ queryKey: ['me'], queryFn: async () => unwrap(await api.GET('/api/v1/me')) })
  const memberships = me.data?.memberships ?? []
  const current = memberships.find((m) => m.workspace.slug === workspace)

  return (
    <DropdownMenu>
      <DropdownMenuTrigger asChild>
        <Button variant="outline" size="sm" className="gap-2">
          <span className="max-w-40 truncate">{current?.workspace.name ?? workspace}</span>
          {current && <span className="text-xs text-muted-foreground">{current.role}</span>}
          <ChevronsUpDown className="opacity-50" />
        </Button>
      </DropdownMenuTrigger>
      <DropdownMenuContent align="start">
        <DropdownMenuLabel>Workspaces</DropdownMenuLabel>
        {memberships.map((m) => (
          <DropdownMenuItem
            key={m.workspace.id}
            onSelect={() => void navigate({ to: '/w/$workspace/projects', params: { workspace: m.workspace.slug } })}
          >
            <Check className={m.workspace.slug === workspace ? '' : 'invisible'} />
            {m.workspace.name}
            <span className="ml-auto text-xs text-muted-foreground">{m.role}</span>
          </DropdownMenuItem>
        ))}
      </DropdownMenuContent>
    </DropdownMenu>
  )
}
