// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { Trash2, UserPlus, Users } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { CopyField } from '@/components/copy-field'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Table, TableBody, TableCell, TableHead, TableHeader, TableRow } from '@/components/ui/table'
import { api, unwrap, type Schemas } from '@/lib/api'
import { formatRelative } from '@/lib/format'
import { useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/team')({ component: Team })

type Role = Schemas['Role']
const roles: Role[] = ['viewer', 'maintainer', 'owner']
const roleHelp: Record<Role, string> = {
  viewer: 'reads everything',
  maintainer: 'manages projects and distributions',
  owner: 'also manages members, credentials and notifications',
}

function Team() {
  const { workspace } = Route.useParams()
  const { can } = useRole(workspace)
  const qc = useQueryClient()
  const membersKey = ['members', workspace]
  const invitesKey = ['invitations', workspace]
  const members = useQuery({ queryKey: membersKey, queryFn: async () => unwrap(await api.GET('/api/v1/members')).items })
  const invitations = useQuery({
    queryKey: invitesKey,
    enabled: can('owner'),
    queryFn: async () => unwrap(await api.GET('/api/v1/invitations')).items,
  })
  const setRole = useMutation({
    mutationFn: async (m: { issuer: string; subject: string; role: Role }) => unwrap(await api.PUT('/api/v1/members', { body: m })),
    onSuccess: () => qc.invalidateQueries({ queryKey: membersKey }),
  })
  const remove = useMutation({
    mutationFn: async (m: { issuer: string; subject: string }) =>
      unwrap(await api.DELETE('/api/v1/members', { params: { query: m } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: membersKey }),
  })
  const revoke = useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE('/api/v1/invitations/{id}', { params: { path: { id } } })),
    onSuccess: () => qc.invalidateQueries({ queryKey: invitesKey }),
  })
  const owner = can('owner')

  return (
    <div className="grid gap-6">
      <div>
        <h1 className="flex items-center gap-2 text-2xl font-semibold">
          <Users className="size-5" /> Team
        </h1>
        <p className="text-sm text-muted-foreground">
          Members sign in with your identity provider. Invite someone with a link; they join with the role you pick.
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>Members</CardTitle>
          <CardDescription>Roles: viewer reads, maintainer edits projects, owner manages the workspace. The last owner cannot be removed.</CardDescription>
        </CardHeader>
        <CardContent>
          {members.isError && <Alert variant="destructive">{members.error.message}</Alert>}
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>Member</TableHead>
                <TableHead>Role</TableHead>
                <TableHead>Joined</TableHead>
                <TableHead />
              </TableRow>
            </TableHeader>
            <TableBody>
              {(members.data ?? []).map((m) => (
                <TableRow key={`${m.issuer}|${m.subject}`}>
                  <TableCell>
                    <div className="font-medium">{m.display_name || m.subject}</div>
                    <code className="text-xs break-all text-muted-foreground">{m.subject}</code>
                  </TableCell>
                  <TableCell>
                    {owner ? (
                      <select
                        className="rounded-md border bg-background px-2 py-1 text-sm"
                        aria-label={`Role of ${m.display_name || m.subject}`}
                        value={m.role}
                        disabled={setRole.isPending}
                        onChange={(e) => setRole.mutate({ issuer: m.issuer, subject: m.subject, role: e.target.value as Role })}
                      >
                        {roles.map((r) => (
                          <option key={r} value={r}>
                            {r}
                          </option>
                        ))}
                      </select>
                    ) : (
                      <Badge variant="secondary">{m.role}</Badge>
                    )}
                  </TableCell>
                  <TableCell className="text-muted-foreground">{formatRelative(m.created_at)}</TableCell>
                  <TableCell className="text-right">
                    {owner && (
                      <Button
                        variant="ghost"
                        size="icon"
                        aria-label={`Remove ${m.display_name || m.subject}`}
                        disabled={remove.isPending}
                        onClick={() => {
                          if (window.confirm(`Remove ${m.display_name || m.subject} from the workspace?`)) remove.mutate({ issuer: m.issuer, subject: m.subject })
                        }}
                      >
                        <Trash2 />
                      </Button>
                    )}
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
          {(setRole.isError || remove.isError) && <Alert variant="destructive">{(setRole.error ?? remove.error)?.message}</Alert>}
        </CardContent>
      </Card>

      {owner ? (
        <>
          <NewInvitation onCreated={() => qc.invalidateQueries({ queryKey: invitesKey })} />
          <Card>
            <CardHeader>
              <CardTitle>Invitations</CardTitle>
              <CardDescription>Links expire after 7 days and work once. A link cannot be shown again after it is created.</CardDescription>
            </CardHeader>
            <CardContent className="grid gap-2">
              {invitations.isError && <Alert variant="destructive">{invitations.error.message}</Alert>}
              {invitations.isSuccess && invitations.data.length === 0 && <p className="text-sm text-muted-foreground">No invitation yet.</p>}
              {(invitations.data ?? []).map((i) => (
                <div key={i.id} className="flex flex-wrap items-center gap-3 rounded-md border p-3 text-sm">
                  <Badge variant={i.status === 'pending' ? 'default' : 'secondary'}>{i.status}</Badge>
                  <span className="font-medium">{i.role}</span>
                  <span className="text-muted-foreground">{i.email_hint || 'no note'}</span>
                  <span className="text-xs text-muted-foreground">
                    {i.accepted_at ? `accepted ${formatRelative(i.accepted_at)}` : `created ${formatRelative(i.created_at)}`}
                  </span>
                  {i.status === 'pending' && (
                    <Button className="ml-auto" variant="outline" size="sm" disabled={revoke.isPending} onClick={() => revoke.mutate(i.id)}>
                      Revoke
                    </Button>
                  )}
                </div>
              ))}
              {revoke.isError && <Alert variant="destructive">{revoke.error.message}</Alert>}
            </CardContent>
          </Card>
        </>
      ) : (
        <Alert>Only workspace owners invite people.</Alert>
      )}
    </div>
  )
}

function NewInvitation({ onCreated }: { onCreated: () => unknown }) {
  const [role, setRole] = useState<Role>('viewer')
  const [hint, setHint] = useState('')
  const create = useMutation({
    mutationFn: async () => unwrap(await api.POST('/api/v1/invitations', { body: { role, email_hint: hint.trim() } })),
    onSuccess: () => {
      setHint('')
      return onCreated()
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    create.mutate()
  }
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <UserPlus className="size-4" /> Invite someone
        </CardTitle>
        <CardDescription>Send them the link yourself. The note is only for you: it is not used to recognize them.</CardDescription>
      </CardHeader>
      <CardContent className="grid gap-4">
        <form className="grid gap-3 sm:grid-cols-[1fr_auto_auto] sm:items-end" onSubmit={submit}>
          <div className="grid gap-1.5">
            <Label htmlFor="invite-hint">Note (an email, a name)</Label>
            <Input id="invite-hint" value={hint} maxLength={320} onChange={(e) => setHint(e.target.value)} placeholder="ada@example.org" />
          </div>
          <div className="grid gap-1.5">
            <Label htmlFor="invite-role">Role</Label>
            <select
              id="invite-role"
              className="h-9 rounded-md border bg-background px-2 text-sm"
              value={role}
              onChange={(e) => setRole(e.target.value as Role)}
            >
              {roles.map((r) => (
                <option key={r} value={r}>
                  {r} ({roleHelp[r]})
                </option>
              ))}
            </select>
          </div>
          <Button type="submit" disabled={create.isPending}>
            Create link
          </Button>
        </form>
        {create.isError && <Alert variant="destructive">{create.error.message}</Alert>}
        {create.isSuccess && (
          <div className="grid gap-2">
            <p className="text-sm">Invitation link for a {create.data.invitation.role}. Copy it now: it is not shown again.</p>
            <CopyField value={create.data.url} label="invitation link" />
          </div>
        )}
      </CardContent>
    </Card>
  )
}
