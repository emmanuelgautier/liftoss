// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Check, Copy, ExternalLink, FileUp, KeyRound, Loader2 } from 'lucide-react'
import { useMemo, useState, type ChangeEvent, type FormEvent } from 'react'
import { api, unwrap, type Schemas } from '@/lib/api'
import { formatRelative, registryLabel } from '@/lib/format'
import { Alert } from './ui/alert'
import { Button } from './ui/button'
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from './ui/card'
import { Input } from './ui/input'
import { Label } from './ui/label'

type Kind = 'github_token' | 'snapcraft_login'
type Distribution = Schemas['Distribution']

const kindByRegistry: Record<string, Kind> = { github: 'github_token', snapcraft: 'snapcraft_login' }
const kindFor = (registry: string): Kind | undefined => kindByRegistry[registry]

function isoDay(d: Date) {
  return d.toISOString().slice(0, 10)
}

function inDays(n: number) {
  const d = new Date()
  d.setUTCDate(d.getUTCDate() + n)
  return isoDay(d)
}

// defaultName names a credential after what it is for.
export function defaultName(d: Distribution): string {
  return d.registry === 'snapcraft' ? `Snapcraft metrics · ${d.identifier}` : `GitHub traffic · ${d.identifier}`
}

// snapCommand exports a login that can only read this snap's metrics, into
// a file only its owner can read.
export function snapCommand(snap: string, expires: string): string {
  return `snapcraft export-login --snaps ${snap} --acls package_metrics --expires ${expires} ${snap}-metrics.login`
}

// githubTokenURL opens GitHub's fine-grained token form pre-filled with
// the only permission traffic needs (docs: "Pre-filling fine-grained
// personal access token details using URL parameters").
export function githubTokenURL(repo: string, expires: string): string {
  const [owner = '', name = ''] = repo.split('/')
  const days = Math.min(366, Math.max(1, Math.round((Date.parse(`${expires}T00:00:00Z`) - Date.now()) / 86_400_000)))
  const q = new URLSearchParams({
    name: `liftoss traffic ${name}`.slice(0, 40),
    description: `Read-only access to the traffic of ${repo} for liftoss. Select only this repository.`,
    target_name: owner,
    expires_in: String(days),
    administration: 'read',
  })
  return `https://github.com/settings/personal-access-tokens/new?${q.toString()}`
}

export function CredentialsCard({ workspace, project }: { workspace: string; project: string }) {
  const qc = useQueryClient()
  const creds = useQuery({
    queryKey: ['credentials', workspace],
    queryFn: async () => unwrap(await api.GET('/api/v1/credentials')).items,
  })
  const dists = useQuery({
    queryKey: ['distributions', workspace, project],
    queryFn: async () => unwrap(await api.GET('/api/v1/projects/{project}/distributions', { params: { path: { project } } })).items,
  })
  const attach = useMutation({
    mutationFn: async ({ id, credential }: { id: string; credential: string | null }) =>
      unwrap(
        await api.PATCH('/api/v1/projects/{project}/distributions/{id}', {
          params: { path: { project, id } },
          body: { credential_id: credential },
        }),
      ),
    onSuccess: () => qc.invalidateQueries({ queryKey: ['distributions', workspace, project] }),
  })
  const eligible = (dists.data ?? []).filter((d) => kindFor(d.registry))

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <KeyRound className="size-4" /> Owner credentials
        </CardTitle>
        <CardDescription>
          Read-only credentials unlock owner-only data (GitHub traffic, Snap installs) once ownership is verified. They are encrypted at rest,
          only decrypted by the worker, and never shown again. That data is never published.
        </CardDescription>
      </CardHeader>
      <CardContent className="space-y-6">
        {eligible.length === 0 ? (
          <p className="text-sm text-muted-foreground">No distribution of this project uses a credential.</p>
        ) : (
          <div className="grid gap-2">
            {eligible.map((d) => (
              <DistributionCredential
                key={d.id}
                dist={d}
                creds={(creds.data ?? []).filter((c) => c.kind === kindFor(d.registry))}
                onChange={(credential) => attach.mutate({ id: d.id, credential })}
                busy={attach.isPending}
              />
            ))}
          </div>
        )}
        {attach.isError && <Alert variant="destructive">{attach.error.message}</Alert>}
        {eligible.length > 0 && (
          <NewCredential workspace={workspace} targets={eligible} onCreated={(dist, c) => attach.mutate({ id: dist.id, credential: c.id })} />
        )}
      </CardContent>
    </Card>
  )
}

function DistributionCredential({
  dist,
  creds,
  onChange,
  busy,
}: {
  dist: Distribution
  creds: Schemas['Credential'][]
  onChange: (credential: string | null) => void
  busy: boolean
}) {
  const current = creds.find((c) => c.id === dist.credential_id)
  return (
    <div className="flex flex-wrap items-center gap-2 rounded-md border p-2 text-sm">
      <span className="font-medium">{registryLabel[dist.registry] ?? dist.registry}</span>
      <code className="text-xs">{dist.identifier}</code>
      <select
        className="ml-auto h-8 rounded-md border bg-background px-2 text-sm"
        value={dist.credential_id ?? ''}
        disabled={busy}
        onChange={(e) => onChange(e.target.value || null)}
        aria-label={`Credential for ${dist.identifier}`}
      >
        <option value="">No credential (public data only)</option>
        {creds.map((c) => (
          <option key={c.id} value={c.id}>
            {c.name}
          </option>
        ))}
      </select>
      {current && <span className="text-xs text-muted-foreground">last used {formatRelative(current.last_used_at)}</span>}
    </div>
  )
}

function CopyLine({ text, label }: { text: string; label: string }) {
  const [copied, setCopied] = useState(false)
  return (
    <div className="flex items-center gap-2">
      <code className="flex-1 overflow-x-auto rounded-md bg-muted px-2 py-1.5 text-xs whitespace-nowrap">{text}</code>
      <Button
        type="button"
        variant="outline"
        size="icon"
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

function NewCredential({
  workspace,
  targets,
  onCreated,
}: {
  workspace: string
  targets: Distribution[]
  onCreated: (d: Distribution, c: Schemas['Credential']) => void
}) {
  const qc = useQueryClient()
  // Preselect a channel that has no credential yet.
  const [targetID, setTargetID] = useState(() => (targets.find((d) => !d.credential_id) ?? targets[0])?.id ?? '')
  const target = targets.find((d) => d.id === targetID) ?? targets[0]
  const [name, setName] = useState('')
  const [expires, setExpires] = useState(inDays(365))
  const [secret, setSecret] = useState('')
  const [fileName, setFileName] = useState('')
  const kind = target ? kindFor(target.registry) : undefined
  const suggested = useMemo(() => (target ? defaultName(target) : ''), [target])

  const create = useMutation({
    mutationFn: async () => {
      if (!kind || !target) throw new Error('pick a channel')
      const body = { kind, name: name.trim() || suggested, secret, expires_at: `${expires}T00:00:00Z` }
      // The secret leaves the component state as soon as it is sent.
      setSecret('')
      setFileName('')
      return { target, credential: unwrap(await api.POST('/api/v1/credentials', { body })) }
    },
    onSuccess: async ({ target, credential }) => {
      setName('')
      await qc.invalidateQueries({ queryKey: ['credentials', workspace] })
      onCreated(target, credential)
    },
  })
  const loadFile = (e: ChangeEvent<HTMLInputElement>) => {
    const f = e.target.files?.[0]
    e.target.value = ''
    if (!f || f.size > 16 * 1024) return
    void f.text().then((t) => {
      setSecret(t)
      setFileName(f.name)
    })
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (secret.trim()) create.mutate()
  }
  if (!target || !kind) return null
  const loginFile = `${target.identifier}-metrics.login`

  return (
    <form onSubmit={submit} className="grid gap-4 border-t pt-4" autoComplete="off">
      <h3 className="text-sm font-medium">Add a credential</h3>
      <div className="flex flex-wrap items-end gap-2">
        <div className="grid gap-1.5">
          <Label htmlFor="cred-target">For</Label>
          <select
            id="cred-target"
            className="h-9 rounded-md border bg-background px-3 text-sm"
            value={target.id}
            onChange={(e) => setTargetID(e.target.value)}
          >
            {targets.map((d) => (
              <option key={d.id} value={d.id}>
                {registryLabel[d.registry] ?? d.registry} · {d.identifier}
              </option>
            ))}
          </select>
        </div>
        <div className="grid gap-1.5">
          <Label htmlFor="cred-expires">Expires</Label>
          <Input id="cred-expires" type="date" value={expires} min={inDays(1)} max={inDays(366)} onChange={(e) => setExpires(e.target.value)} className="w-40" />
        </div>
        <div className="grid flex-1 gap-1.5">
          <Label htmlFor="cred-name">Name</Label>
          <Input id="cred-name" placeholder={suggested} value={name} onChange={(e) => setName(e.target.value)} maxLength={200} />
        </div>
      </div>

      {kind === 'snapcraft_login' ? (
        <div className="grid gap-2 text-sm">
          <p>
            1. On a machine where you can sign in to the Snap Store, run this. It asks for your Ubuntu One login and writes a login that can only read{' '}
            <code>{target.identifier}</code>&apos;s metrics until {expires}:
          </p>
          <CopyLine label="command" text={snapCommand(target.identifier, expires)} />
          <p className="flex flex-wrap items-center gap-2">
            2. Load <code>{loginFile}</code>
            <label className="inline-flex cursor-pointer items-center gap-1.5 rounded-md border px-2 py-1 text-xs hover:bg-accent">
              <FileUp className="size-3.5" /> Choose file
              <input type="file" className="sr-only" onChange={loadFile} />
            </label>
            or paste its content below. Then delete it: <code>rm -f {loginFile}</code>
          </p>
        </div>
      ) : (
        <div className="grid gap-2 text-sm">
          <p>
            1.{' '}
            <a className="inline-flex items-center gap-1 underline underline-offset-2" href={githubTokenURL(target.identifier, expires)} target="_blank" rel="noreferrer noopener">
              Create the token on GitHub <ExternalLink className="size-3" />
            </a>{' '}
            (pre-filled: Administration read-only, expiring {expires}). Under <em>Repository access</em>, choose <em>Only select repositories</em> →{' '}
            <code>{target.identifier}</code>.
          </p>
          <p>2. Paste the token below.</p>
        </div>
      )}

      <div className="grid gap-1.5">
        <Label htmlFor="secret">{kind === 'snapcraft_login' ? 'Exported login' : 'Token'}</Label>
        <textarea
          id="secret"
          className="min-h-20 rounded-md border bg-background p-2 font-mono text-xs"
          placeholder={kind === 'snapcraft_login' ? `content of ${loginFile}` : 'github_pat_…'}
          value={fileName ? `(loaded from ${fileName})` : secret}
          readOnly={fileName !== ''}
          onChange={(e) => setSecret(e.target.value)}
          spellCheck={false}
          autoComplete="off"
        />
        {fileName && (
          <button type="button" className="w-fit text-xs underline" onClick={() => {
              setSecret('')
              setFileName('')
            }}>
            Clear
          </button>
        )}
      </div>
      <div className="flex items-center gap-2">
        <Button type="submit" variant="outline" disabled={create.isPending || !secret.trim()}>
          {create.isPending && <Loader2 className="animate-spin" />} Store and attach to {target.identifier}
        </Button>
        {create.isError && <span className="text-sm text-destructive">{create.error.message}</span>}
      </div>
    </form>
  )
}
