// SPDX-License-Identifier: AGPL-3.0-only
import { useMutation, useQueryClient } from '@tanstack/react-query'
import { useNavigate } from '@tanstack/react-router'
import { Loader2, Plus, Search } from 'lucide-react'
import { useState, type FormEvent } from 'react'
import { api, unwrap, type Schemas } from '@/lib/api'
import { registryLabel } from '@/lib/format'
import { Alert } from './ui/alert'
import { Badge } from './ui/badge'
import { Button } from './ui/button'
import { Dialog, DialogContent, DialogDescription, DialogFooter, DialogHeader, DialogTitle, DialogTrigger } from './ui/dialog'
import { Input } from './ui/input'
import { Label } from './ui/label'

type Candidate = Schemas['Candidate']

const key = (c: Candidate) => `${c.registry}:${c.identifier}`

// Candidates at or above this confidence are ticked by default. Packages
// only ecosyste.ms knows about (0.75) are offered but not ticked.
const PRESELECT = 0.8

// AddProjectDialog: GitHub URL → discovery → pick candidates → create.
export function AddProjectDialog({ workspace }: { workspace: string }) {
  const [open, setOpen] = useState(false)
  const [repoURL, setRepoURL] = useState('')
  const [selected, setSelected] = useState<Set<string>>(new Set())
  const qc = useQueryClient()
  const navigate = useNavigate()

  const discover = useMutation({
    mutationFn: async (repo_url: string) => unwrap(await api.POST('/api/v1/discover', { body: { repo_url } })),
    onSuccess: (res) => {
      setSelected(new Set(res.candidates.filter((c) => c.supported && c.confidence >= PRESELECT).map(key)))
    },
  })
  const create = useMutation({
    mutationFn: async () => {
      const candidates = discover.data?.candidates ?? []
      const distributions = candidates
        .filter((c) => selected.has(key(c)))
        .map((c) => ({ registry: c.registry as Schemas['Registry'], identifier: c.identifier, discovered_from: c.source, confidence: c.confidence, enabled: true }))
      return unwrap(await api.POST('/api/v1/projects', { body: { repo_url: repoURL, distributions } }))
    },
    onSuccess: async (p) => {
      await qc.invalidateQueries({ queryKey: ['projects', workspace] })
      setOpen(false)
      void navigate({ to: '/w/$workspace/projects/$project', params: { workspace, project: p.slug } })
    },
  })

  const reset = (o: boolean) => {
    setOpen(o)
    if (!o) {
      discover.reset()
      create.reset()
      setRepoURL('')
    }
  }
  const submit = (e: FormEvent) => {
    e.preventDefault()
    if (repoURL.trim()) discover.mutate(repoURL.trim())
  }
  const toggle = (k: string) =>
    setSelected((s) => {
      const n = new Set(s)
      if (n.has(k)) n.delete(k)
      else n.add(k)
      return n
    })

  return (
    <Dialog open={open} onOpenChange={reset}>
      <DialogTrigger asChild>
        <Button>
          <Plus /> Add project
        </Button>
      </DialogTrigger>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>Add a project</DialogTitle>
          <DialogDescription>
            Paste a public GitHub repository. liftoss reads its manifests, build files and workflows to find where it is published.
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex items-end gap-2">
          <div className="grid flex-1 gap-1.5">
            <Label htmlFor="repo">Repository URL</Label>
            <Input id="repo" placeholder="https://github.com/acme/widget" value={repoURL} onChange={(e) => setRepoURL(e.target.value)} autoFocus />
          </div>
          <Button type="submit" variant="outline" disabled={discover.isPending || !repoURL.trim()}>
            {discover.isPending ? <Loader2 className="animate-spin" /> : <Search />} Detect
          </Button>
        </form>
        {discover.isError && <Alert variant="destructive">{discover.error.message}</Alert>}
        {discover.data && (
          <div className="grid max-h-80 gap-2 overflow-y-auto">
            <p className="text-sm text-muted-foreground">
              GitHub ({discover.data.repo_url.replace('https://github.com/', '')}) is always tracked. Pick the channels to add:
            </p>
            {discover.data.candidates.length === 0 && <p className="text-sm">No other distribution detected. You can add some later.</p>}
            {discover.data.candidates.map((c) => (
              <label key={key(c)} className="flex cursor-pointer items-start gap-3 rounded-md border p-3 text-sm has-[:disabled]:cursor-default has-[:disabled]:opacity-60">
                <input type="checkbox" className="mt-1" checked={selected.has(key(c))} disabled={!c.supported} onChange={() => toggle(key(c))} />
                <div className="grid flex-1 gap-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium">{registryLabel[c.registry] ?? c.registry}</span>
                    <code className="text-xs">{c.identifier}</code>
                    <Badge variant={c.confidence >= 0.9 ? 'success' : c.confidence >= 0.6 ? 'secondary' : 'warning'}>
                      {Math.round(c.confidence * 100)}%
                    </Badge>
                    {!c.supported && <Badge variant="outline">not supported yet</Badge>}
                  </div>
                  <span className="text-xs text-muted-foreground">
                    {c.reason} · from {c.source}
                  </span>
                </div>
              </label>
            ))}
            {discover.data.warnings.map((w) => (
              <Alert key={w}>{w}</Alert>
            ))}
          </div>
        )}
        {create.isError && <Alert variant="destructive">{create.error.message}</Alert>}
        <DialogFooter>
          <Button disabled={!discover.data || create.isPending} onClick={() => create.mutate()}>
            {create.isPending && <Loader2 className="animate-spin" />} Add project
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  )
}
