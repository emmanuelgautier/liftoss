// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { createFileRoute } from '@tanstack/react-router'
import { Bell, Loader2, Send, Trash2 } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { Alert } from '@/components/ui/alert'
import { Badge } from '@/components/ui/badge'
import { Button } from '@/components/ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from '@/components/ui/card'
import { Input } from '@/components/ui/input'
import { Label } from '@/components/ui/label'
import { Switch } from '@/components/ui/switch'
import { api, unwrap, type Schemas } from '@/lib/api'
import { formatRelative } from '@/lib/format'
import { useRole } from '@/lib/hooks'

export const Route = createFileRoute('/w/$workspace/notifications')({ component: Notifications })

type Channel = Schemas['NotificationChannel']
type Kind = Channel['kind']

export const eventLabels: Record<string, string> = {
  'security.alert': 'Security alerts (possible account takeovers)',
  'milestone.crossed': 'Milestones (installs, stars)',
  'release.detected': 'New releases',
  'listing.removed': 'Listing removed from an MCP registry or directory',
  'collection.failing': 'Collection failing for 3 days',
  'digest.weekly': 'Weekly digest (Mondays)',
  'digest.monthly': 'Monthly digest (1st of the month)',
  'collection.completed': 'Every collection that completes (automation)',
  'finding.opened': 'A finding is opened (automation)',
  'finding.resolved': 'A finding is resolved (automation)',
}
// Frequent events that only generic webhooks can receive.
const automationEvents = ['collection.completed', 'finding.opened', 'finding.resolved']
const kindLabels: Record<string, string> = { webhook: 'Webhook', slack: 'Slack', discord: 'Discord', matrix: 'Matrix', email: 'Email' }
const urlPlaceholder: Record<string, string> = {
  webhook: 'https://hooks.example.org/liftoss',
  slack: 'https://hooks.slack.com/services/…',
  discord: 'https://discord.com/api/webhooks/…',
  matrix: 'https://matrix.example.org (homeserver)',
}

function Notifications() {
  const { workspace } = Route.useParams()
  const { can } = useRole(workspace)
  const qc = useQueryClient()
  const key = ['notification-channels', workspace]
  const q = useQuery({
    queryKey: key,
    enabled: can('owner'),
    queryFn: async () => unwrap(await api.GET('/api/v1/notification-channels')),
  })
  const projects = useQuery({
    queryKey: ['projects', workspace],
    enabled: can('owner'),
    queryFn: async () => unwrap(await api.GET('/api/v1/projects')).items,
  })
  const projectName = (id: string) => projects.data?.find((p) => p.id === id)?.name ?? 'a deleted project'
  const refresh = () => qc.invalidateQueries({ queryKey: key })
  const patch = useMutation({
    mutationFn: async ({ id, enabled }: { id: string; enabled: boolean }) =>
      unwrap(await api.PATCH('/api/v1/notification-channels/{id}', { params: { path: { id } }, body: { enabled } })),
    onSuccess: refresh,
  })
  const remove = useMutation({
    mutationFn: async (id: string) => unwrap(await api.DELETE('/api/v1/notification-channels/{id}', { params: { path: { id } } })),
    onSuccess: refresh,
  })
  const test = useMutation({
    mutationFn: async (id: string) => unwrap(await api.POST('/api/v1/notification-channels/{id}/test', { params: { path: { id } } })),
    // The worker sends it: the result shows up as the channel's last status.
    onSuccess: () => setTimeout(() => void refresh(), 6000),
  })

  if (!can('owner')) {
    return <Alert>Only workspace owners manage notification channels.</Alert>
  }
  const channels = q.data?.items ?? []
  return (
    <div className="grid gap-6">
      <div>
        <h1 className="flex items-center gap-2 text-2xl font-semibold">
          <Bell className="size-5" /> Notifications
        </h1>
        <p className="text-sm text-muted-foreground">
          Send security alerts and milestones to a chat or your own service. The target URL is a secret: it is encrypted at rest, only decrypted by the
          worker and never shown again.
        </p>
      </div>
      <Card>
        <CardHeader>
          <CardTitle>Channels</CardTitle>
          <CardDescription>A channel only receives the events it subscribed to.</CardDescription>
        </CardHeader>
        <CardContent className="grid gap-2">
          {q.isError && <Alert variant="destructive">{q.error.message}</Alert>}
          {q.isSuccess && channels.length === 0 && <p className="text-sm text-muted-foreground">No channel yet.</p>}
          {channels.map((c) => (
            <div key={c.id} className="flex flex-wrap items-center gap-3 rounded-md border p-3 text-sm">
              <Badge variant="secondary">{kindLabels[c.kind] ?? c.kind}</Badge>
              <span className="font-medium">{c.name}</span>
              <code className="text-xs text-muted-foreground">{c.host}</code>
              <span className="text-xs text-muted-foreground">{c.events.map((e) => eventLabels[e] ?? e).join(' · ')}</span>
              <span className="text-xs text-muted-foreground">
                {c.projects.length === 0 ? 'all projects' : c.projects.map(projectName).join(', ')}
              </span>
              <span className="ml-auto flex items-center gap-2">
                <span className="text-xs text-muted-foreground">
                  {c.last_attempt_at ? (
                    <>
                      last: <span className={c.last_status === 'ok' ? '' : 'text-destructive'}>{c.last_status}</span> {formatRelative(c.last_attempt_at)}
                    </>
                  ) : (
                    'never used'
                  )}
                </span>
                <Switch
                  checked={c.enabled}
                  disabled={patch.isPending}
                  onCheckedChange={(enabled) => patch.mutate({ id: c.id, enabled })}
                  aria-label={`${c.name} enabled`}
                />
                <Button variant="outline" size="sm" disabled={test.isPending} onClick={() => test.mutate(c.id)}>
                  <Send /> Test
                </Button>
                <Button
                  variant="ghost"
                  size="icon"
                  aria-label={`Delete ${c.name}`}
                  disabled={remove.isPending}
                  onClick={() => {
                    if (window.confirm(`Delete the channel “${c.name}”?`)) remove.mutate(c.id)
                  }}
                >
                  <Trash2 />
                </Button>
              </span>
            </div>
          ))}
          {test.isSuccess && <p className="text-xs text-muted-foreground">Test queued: the worker sends it within seconds.</p>}
          {(patch.isError || remove.isError || test.isError) && (
            <Alert variant="destructive">{(patch.error ?? remove.error ?? test.error)?.message}</Alert>
          )}
        </CardContent>
      </Card>
      <NewChannel
        events={q.data?.events ?? []}
        allowedHosts={q.data?.allowed_hosts ?? []}
        emailEnabled={q.data?.email_enabled ?? false}
        projects={projects.data ?? []}
        onCreated={refresh}
      />
    </div>
  )
}

function NewChannel({
  events,
  allowedHosts,
  emailEnabled,
  projects,
  onCreated,
}: {
  events: string[]
  allowedHosts: string[]
  emailEnabled: boolean
  projects: Schemas['Project'][]
  onCreated: () => unknown
}) {
  const [kind, setKind] = useState<Kind>('slack')
  const [name, setName] = useState('')
  const [url, setURL] = useState('')
  const [secret, setSecret] = useState('')
  const [room, setRoom] = useState('')
  const [to, setTo] = useState('')
  // Every event is subscribed to unless unchecked; every project is followed unless some are picked.
  const [unchecked, setUnchecked] = useState<string[]>(['release.detected', 'collection.failing', 'digest.weekly', 'digest.monthly', ...automationEvents])
  const [followed, setFollowed] = useState<string[]>([])
  const offered = events.filter((e) => kind === 'webhook' || !automationEvents.includes(e))
  const subscribed = offered.filter((e) => !unchecked.includes(e))
  const ready =
    name.trim() !== '' &&
    subscribed.length > 0 &&
    (kind === 'email' ? to.trim() !== '' : url.trim() !== '') &&
    (kind !== 'matrix' || (room.trim() !== '' && secret !== ''))
  const create = useMutation({
    mutationFn: async () => {
      const body = {
        kind,
        name: name.trim(),
        events: subscribed as ('security.alert' | 'milestone.crossed')[],
        projects: followed,
        ...(kind === 'email' ? { to: to.trim() } : { url: url.trim() }),
        ...(kind === 'matrix' ? { room: room.trim(), secret } : kind === 'webhook' && secret ? { secret } : {}),
      }
      // Targets and secrets leave the component state as soon as they are sent.
      setURL('')
      setSecret('')
      setTo('')
      return unwrap(await api.POST('/api/v1/notification-channels', { body }))
    },
    onSuccess: () => {
      setName('')
      return onCreated()
    },
  })
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (ready) create.mutate()
  }
  const toggle = (e: string) => setUnchecked((cur) => (cur.includes(e) ? cur.filter((x) => x !== e) : [...cur, e]))
  const follow = (slug: string) => setFollowed((cur) => (cur.includes(slug) ? cur.filter((x) => x !== slug) : [...cur, slug]))
  return (
    <Card>
      <CardHeader>
        <CardTitle>Add a channel</CardTitle>
        <CardDescription>
          Allowed hosts (set by the operator in <code>notifications.allowed_hosts</code>): {allowedHosts.length ? allowedHosts.join(', ') : 'none'}.
          {!emailEnabled && ' Email needs the operator to configure notifications.smtp.'}
        </CardDescription>
      </CardHeader>
      <CardContent>
        <form onSubmit={submit} className="grid gap-4" autoComplete="off">
          <div className="flex flex-wrap items-end gap-2">
            <div className="grid gap-1.5">
              <Label htmlFor="ch-kind">Type</Label>
              <select id="ch-kind" className="h-9 rounded-md border bg-background px-3 text-sm" value={kind} onChange={(e) => setKind(e.target.value as Kind)}>
                {Object.entries(kindLabels).map(([k, label]) => (
                  <option key={k} value={k} disabled={k === 'email' && !emailEnabled}>
                    {label}
                  </option>
                ))}
              </select>
            </div>
            <div className="grid flex-1 gap-1.5">
              <Label htmlFor="ch-name">Name</Label>
              <Input id="ch-name" value={name} onChange={(e) => setName(e.target.value)} maxLength={200} placeholder="#releases" />
            </div>
          </div>
          {kind === 'email' ? (
            <div className="grid gap-1.5">
              <Label htmlFor="ch-to">Recipient</Label>
              <Input id="ch-to" type="email" value={to} onChange={(e) => setTo(e.target.value)} placeholder="maintainers@example.org" autoComplete="off" />
            </div>
          ) : (
            <div className="grid gap-1.5">
              <Label htmlFor="ch-url">{kind === 'matrix' ? 'Homeserver URL' : 'URL'}</Label>
              <Input id="ch-url" type="password" value={url} onChange={(e) => setURL(e.target.value)} placeholder={urlPlaceholder[kind]} autoComplete="off" spellCheck={false} />
            </div>
          )}
          {kind === 'matrix' && (
            <div className="grid gap-1.5">
              <Label htmlFor="ch-room">Room ID</Label>
              <Input id="ch-room" value={room} onChange={(e) => setRoom(e.target.value)} placeholder="!abc123:example.org" spellCheck={false} />
              <p className="text-xs text-muted-foreground">The room ID (Room settings → Advanced), not its alias. The account of the token must be in the room.</p>
            </div>
          )}
          {(kind === 'webhook' || kind === 'matrix') && (
            <div className="grid gap-1.5">
              <Label htmlFor="ch-secret">{kind === 'matrix' ? 'Access token' : 'Signing secret (optional)'}</Label>
              <Input id="ch-secret" type="password" value={secret} onChange={(e) => setSecret(e.target.value)} maxLength={500} autoComplete="off" />
              {kind === 'webhook' && (
                <p className="text-xs text-muted-foreground">
                  The body is signed with HMAC-SHA256 in the <code>X-Liftoss-Signature</code> header (<code>sha256=…</code>).
                </p>
              )}
            </div>
          )}
          <fieldset className="grid gap-1.5">
            <legend className="mb-1 text-sm font-medium">Events</legend>
            {offered.map((e) => (
              <label key={e} className="flex items-center gap-2 text-sm">
                <input type="checkbox" checked={subscribed.includes(e)} onChange={() => toggle(e)} />
                {eventLabels[e] ?? e}
              </label>
            ))}
          </fieldset>
          {projects.length > 1 && (
            <fieldset className="grid gap-1.5">
              <legend className="mb-1 text-sm font-medium">Projects</legend>
              <p className="text-xs text-muted-foreground">Leave all unchecked to follow every project.</p>
              {projects.map((p) => (
                <label key={p.id} className="flex items-center gap-2 text-sm">
                  <input type="checkbox" checked={followed.includes(p.slug)} onChange={() => follow(p.slug)} />
                  {p.name}
                </label>
              ))}
            </fieldset>
          )}
          <div className="flex items-center gap-2">
            <Button type="submit" disabled={create.isPending || !ready}>
              {create.isPending && <Loader2 className="animate-spin" />} Add channel
            </Button>
            {create.isError && <span className="text-sm text-destructive">{create.error.message}</span>}
          </div>
        </form>
      </CardContent>
    </Card>
  )
}
