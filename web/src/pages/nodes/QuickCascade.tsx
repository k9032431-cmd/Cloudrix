import { useState, type FormEvent, type ReactNode } from 'react'
import { post } from '../../lib/api'
import { useFetch } from '../../lib/hooks'
import { useI18n } from '../../lib/i18n'
import type { Group, Node } from '../../lib/types'
import { Button, ErrorNote, Field, Input, Modal, Select, Toggle } from '../../components/ui'

export interface CascadePort {
  node: string
  address: string
  tag: string
  port: number
  network: 'tcp' | 'udp'
}

interface Result {
  ports: CascadePort[]
  exit_node: string
  exit_address: string
  bridge_port: number
}

// QuickCascade sets up "entry → exit" in one go: the panel makes a key of
// each chosen kind on every entry node and sends their traffic out through
// the exit node.
export function QuickCascade({ nodes, onClose, onDone }: { nodes: Node[]; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n()
  const { data: groups } = useFetch<Group[]>('/api/groups')
  const usable = nodes.filter((n) => n.status !== 'disabled')
  const [entries, setEntries] = useState<number[]>([])
  const [exit, setExit] = useState(0)
  const [name, setName] = useState('')
  const [sni, setSni] = useState('www.microsoft.com')
  const [kinds, setKinds] = useState({ hysteria2: true, reality: true, http: true })
  const [picked, setPicked] = useState<number[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [result, setResult] = useState<Result | null>(null)
  const groupIDs = picked ?? (groups?.length ? [groups[0].id] : [])
  const flip = (list: number[], id: number) => (list.includes(id) ? list.filter((x) => x !== id) : [...list, id])
  const ready = entries.length > 0 && exit > 0 && groupIDs.length > 0 && (kinds.hysteria2 || kinds.reality || kinds.http)

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      setResult(await post<Result>('/api/cascades/quick', { entry_node_ids: entries, exit_node_id: exit, name, sni, ...kinds, group_ids: groupIDs }))
      onDone()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  if (result) {
    return (
      <Modal open onClose={onClose} title={t('qc.done')} footer={<Button onClick={onClose}>{t('qc.close')}</Button>}>
        <p className="text-[13.5px] text-foreground">{t('qc.openPorts')}</p>
        <ul className="mt-3 grid gap-2 text-[13px]">
          {result.ports.map((p) => (
            <PortRow key={p.tag} node={p.node} address={p.address} port={p.port} network={p.network} />
          ))}
          <PortRow node={result.exit_node} address={result.exit_address} port={result.bridge_port} network="tcp" />
        </ul>
        <p className="hint mt-3">{t('qc.refresh')}</p>
      </Modal>
    )
  }

  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={t('qc.title')}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" form="qc-form" loading={busy} disabled={!ready}>
            {t('common.create')}
          </Button>
        </>
      }
    >
      <form id="qc-form" onSubmit={submit} className="grid gap-4">
        <p className="text-[13.5px] text-muted-foreground">{t('qc.desc')}</p>
        <ErrorNote error={error} />
        <Section label={t('qc.exit')} hint={t('qc.exitHint')}>
          <Select
            value={exit || ''}
            onChange={(e) => {
              const id = Number(e.target.value)
              setExit(id)
              setEntries((list) => list.filter((x) => x !== id))
            }}
          >
            <option value="">—</option>
            {usable.map((n) => (
              <option key={n.id} value={n.id}>
                {n.name} · {n.address}
              </option>
            ))}
          </Select>
        </Section>
        <Section label={t('qc.entries')} hint={t('qc.entriesHint')}>
          <Picks options={usable.filter((n) => n.id !== exit)} value={entries} onFlip={(id) => setEntries(flip(entries, id))} />
        </Section>
        <Section label={t('qc.kinds')} hint={t('qc.kindsHint')}>
          <div className="grid gap-2.5">
            <Toggle checked={kinds.hysteria2} onChange={(v) => setKinds({ ...kinds, hysteria2: v })} label={t('qc.hy2')} />
            <Toggle checked={kinds.reality} onChange={(v) => setKinds({ ...kinds, reality: v })} label={t('qc.reality')} />
            <Toggle checked={kinds.http} onChange={(v) => setKinds({ ...kinds, http: v })} label={t('qc.http')} />
          </div>
        </Section>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('qc.name')} hint={t('qc.nameHint')}>
            <Input value={name} onChange={(e) => setName(e.target.value)} maxLength={64} placeholder={usable.find((n) => n.id === exit)?.name ?? '🇸🇪 Sweden'} />
          </Field>
          <Field label={t('qc.sni')} hint={t('qc.sniHint')}>
            <Input value={sni} onChange={(e) => setSni(e.target.value.trim())} placeholder="www.microsoft.com" required />
          </Field>
        </div>
        <Section label={t('qc.groups')} hint={t('qc.groupsHint')}>
          <Picks options={groups ?? []} value={groupIDs} onFlip={(id) => setPicked(flip(groupIDs, id))} />
        </Section>
      </form>
    </Modal>
  )
}

// Section is a field around several controls (a label would pass its clicks on
// to the first of them).
export function Section({ label, hint, children }: { label: string; hint: string; children: ReactNode }) {
  return (
    <div role="group" aria-label={label} className="grid min-w-0 content-start gap-1.5">
      <span className="label">{label}</span>
      {children}
      <span className="hint">{hint}</span>
    </div>
  )
}

export function Picks({ options, value, onFlip }: { options: { id: number; name: string }[]; value: number[]; onFlip: (id: number) => void }) {
  return (
    <div className="flex flex-wrap gap-2">
      {options.map((o) => (
        <button
          type="button"
          key={o.id}
          aria-pressed={value.includes(o.id)}
          onClick={() => onFlip(o.id)}
          className={
            'rounded-lg px-3 py-1.5 text-xs font-medium ring-1 ring-inset transition-colors ' +
            (value.includes(o.id) ? 'bg-primary text-primary-foreground ring-primary' : 'text-muted-foreground ring-border hover:bg-muted/60')
          }
        >
          {o.name}
        </button>
      ))}
    </div>
  )
}

export function PortRow({ node, address, port, network }: { node: string; address: string; port: number; network: string }) {
  return (
    <li className="flex items-center justify-between gap-3 rounded-lg bg-muted px-3 py-2 ring-1 ring-inset ring-border">
      <span className="min-w-0 truncate text-foreground">
        {node} <span className="font-mono text-xs text-muted-foreground">{address}</span>
      </span>
      <span className="shrink-0 font-mono text-foreground">
        {network.toUpperCase()} {port}
      </span>
    </li>
  )
}
