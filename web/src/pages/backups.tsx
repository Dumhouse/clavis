import { useState } from 'react'
import { useParams } from '@tanstack/react-router'
import { Download, KeyRound, Upload } from 'lucide-react'

import { api } from '@/api/client'
import { Button } from '@/components/ui/button'
import { Input } from '@/components/ui/field'
import { confirmAction } from '@/components/ui/dialogs'
import { apiErrorMessage } from '@/lib/api-error'
import { useCurrentOrg } from '@/lib/org'

const MAX_ARCHIVE = 32 * 1024 * 1024

function saveFile(name: string, blob: Blob) {
  const url = URL.createObjectURL(blob)
  const link = document.createElement('a')
  link.href = url
  link.download = name
  link.click()
  window.setTimeout(() => {
    URL.revokeObjectURL(url)
  }, 1_000)
}

function toBase64(bytes: Uint8Array) {
  let binary = ''
  for (let offset = 0; offset < bytes.length; offset += 16384) {
    binary += String.fromCharCode(...bytes.subarray(offset, offset + 16384))
  }
  return btoa(binary)
}

type Target = { org: string; project: string; count: number; applied: boolean }

export function BackupsPage() {
  const { org } = useCurrentOrg()
  const { project } = useParams({ strict: false }) as { project?: string }
  return (
    <BackupPanel
      key={project ? `${org?.slug ?? ''}/${project}` : 'all'}
      orgSlug={org?.slug}
      project={project}
    />
  )
}

function BackupPanel({
  orgSlug,
  project,
}: {
  orgSlug: string | undefined
  project: string | undefined
}) {
  const [backupKey, setBackupKey] = useState('')
  const [restoreKey, setRestoreKey] = useState('')
  const [file, setFile] = useState<File>()
  const [preview, setPreview] = useState<Target[]>()
  const [applied, setApplied] = useState(false)
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState('')
  const scope = project && orgSlug ? { org: orgSlug, project } : {}
  const ready = window.isSecureContext && /^[a-f\d]{64}$/i.test(backupKey.trim())
  const restorable =
    window.isSecureContext &&
    file &&
    (!project || orgSlug) &&
    /^[a-f\d]{64}$/i.test(restoreKey.trim())

  async function exportBackup() {
    setBusy(true)
    setError('')
    try {
      const result = await api.POST('/api/v1/backups/portable', {
        body: { ...scope, recovery_key: backupKey.trim() },
      })
      if (result.error || !result.data?.archive) {
        throw new Error(apiErrorMessage(result.error, 'Could not create the backup.'))
      }
      const bytes = Uint8Array.from(atob(result.data.archive), (char) => char.charCodeAt(0))
      saveFile(
        `clavis-${project ?? 'all-projects'}-${new Date().toISOString().slice(0, 10)}.clvportable`,
        new Blob([bytes], { type: 'application/octet-stream' }),
      )
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Backup failed.')
    } finally {
      setBusy(false)
    }
  }

  async function restore(confirm: boolean) {
    if (!file) return
    if (
      confirm &&
      !(await confirmAction('Restore these secrets as new versions in the listed projects?'))
    )
      return
    setBusy(true)
    setError('')
    setApplied(false)
    if (!confirm) setPreview(undefined)
    try {
      if (file.size > MAX_ARCHIVE) throw new Error('This archive exceeds the 32 MiB limit.')
      const archive = toBase64(new Uint8Array(await file.arrayBuffer()))
      const result = await api.POST('/api/v1/backups/restore', {
        body: {
          archive,
          recovery_key: restoreKey.trim(),
          confirm,
          ...scope,
        },
      })
      if (result.error || !result.data?.projects) {
        throw new Error(apiErrorMessage(result.error, 'Could not open or restore the backup.'))
      }
      setPreview(result.data.projects)
      setApplied(confirm)
      if (result.data.failed)
        setError('Restore stopped. The table shows which projects were restored.')
    } catch (cause) {
      setError(cause instanceof Error ? cause.message : 'Restore failed.')
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="flex max-w-3xl flex-col gap-6">
      <div>
        <h1 className="font-head text-2xl font-semibold tracking-tight">Backups</h1>
        <p className="mt-1 text-muted">
          Encrypted copies of secrets for {project ?? 'all your accessible projects'}.
        </p>
      </div>
      {!window.isSecureContext && (
        <p role="alert">Open Clavis over HTTPS to use portable backups.</p>
      )}
      <section className="space-y-3 rounded-app border border-border p-4">
        <h2 className="font-head text-lg font-semibold">Create a backup</h2>
        <p className="text-sm text-muted">
          Generate a recovery key or use one from a trusted key file. Store it separately from the
          archive.
        </p>
        <label className="block text-sm">
          Recovery key
          <Input
            type="password"
            autoComplete="off"
            spellCheck={false}
            value={backupKey}
            onChange={(event) => {
              setBackupKey(event.target.value)
            }}
          />
        </label>
        <div className="flex flex-wrap gap-2">
          <Button
            variant="secondary"
            disabled={busy || !window.isSecureContext}
            onClick={() => {
              const random = crypto.getRandomValues(new Uint8Array(32))
              setBackupKey(
                Array.from(random, (byte) => byte.toString(16).padStart(2, '0')).join(''),
              )
            }}
          >
            <KeyRound className="size-4" /> Generate key
          </Button>
          <Button
            variant="secondary"
            disabled={busy || !ready}
            onClick={() => {
              saveFile(
                'clavis-recovery.key',
                new Blob([backupKey.trim() + '\n'], { type: 'application/octet-stream' }),
              )
            }}
          >
            Save key
          </Button>
          <Button
            disabled={busy || !ready || Boolean(project && !orgSlug)}
            onClick={() => void exportBackup()}
          >
            <Download className="size-4" /> Download backup
          </Button>
        </div>
      </section>
      <section className="space-y-3 rounded-app border border-border p-4">
        <h2 className="font-head text-lg font-semibold">Restore from a backup</h2>
        <p className="text-sm text-muted">
          Preview the destinations first. Existing values become new versions and unlisted secrets
          stay in place.
        </p>
        <label className="block text-sm">
          Encrypted archive
          <Input
            type="file"
            accept=".clvportable"
            disabled={busy}
            onChange={(event) => {
              setFile(event.target.files?.[0])
              setPreview(undefined)
            }}
          />
        </label>
        <label className="block text-sm">
          Recovery key
          <Input
            type="password"
            autoComplete="off"
            spellCheck={false}
            disabled={busy}
            value={restoreKey}
            onChange={(event) => {
              setRestoreKey(event.target.value)
              setPreview(undefined)
            }}
          />
        </label>
        <div className="flex flex-wrap gap-2">
          <Button
            variant="secondary"
            disabled={busy || !restorable}
            onClick={() => void restore(false)}
          >
            <Upload className="size-4" /> Preview restore
          </Button>
          <Button
            disabled={busy || !restorable || !preview || applied}
            onClick={() => void restore(true)}
          >
            Restore secrets
          </Button>
        </div>
        {preview && (
          <table className="w-full text-left text-sm">
            <thead>
              <tr>
                <th>Project</th>
                <th>Secrets</th>
                <th>Status</th>
              </tr>
            </thead>
            <tbody>
              {preview.map((target) => (
                <tr key={`${target.org}/${target.project}`}>
                  <td>
                    {target.org}/{target.project}
                  </td>
                  <td>{target.count}</td>
                  <td>{target.applied ? 'Restored' : applied ? 'Pending' : 'Ready'}</td>
                </tr>
              ))}
            </tbody>
          </table>
        )}
      </section>
      {busy && <p role="status">Working…</p>}
      {error && (
        <p role="alert" className="text-sm text-danger">
          {error}
        </p>
      )}
      <p className="text-sm text-muted">
        Portable archives contain current, directly stored secrets. Instance operators can use the
        separate database backup tools for full recovery.
      </p>
    </div>
  )
}
