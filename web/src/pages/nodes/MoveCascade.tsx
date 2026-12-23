import { useState, type FormEvent } from 'react'
import { post } from '../../lib/api'
import { useI18n } from '../../lib/i18n'
import type { Inbound, Node } from '../../lib/types'
import { Button, ErrorNote, Modal, Select } from '../../components/ui'
import { Picks, PortRow, Section, type CascadePort } from './QuickCascade'

// cascadesOf lists the inbounds that enter at one node and leave at another.
export const cascadesOf = (inbounds: Inbound[] | null | undefined) =>
  (inbounds ?? []).filter((ib) => ib.node_id != null && ib.settings.exit_node_id != null)

// MoveCascade gives cascades another entry node; keys, names and exits stay.
export function MoveCascade({ nodes, inbounds, onClose, onDone }: { nodes: Node[]; inbounds: Inbound[]; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n()
  const cascades = cascadesOf(inbounds)
  const sources = nodes.filter((n) => cascades.some((ib) => ib.node_id === n.id))
  const [from, setFrom] = useState(sources[0]?.id ?? 0)
  const [to, setTo] = useState(0)
  const [picked, setPicked] = useState<number[] | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [ports, setPorts] = useState<CascadePort[] | null>(null)
  const exits = nodes.filter((n) => cascades.some((ib) => ib.node_id === from && ib.settings.exit_node_id === n.id))
  const chosen = picked ?? exits.map((n) => n.id)
  const targets = nodes.filter((n) => n.id !== from && n.status !== 'disabled' && !chosen.includes(n.id))

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      const res = await post<{ ports: CascadePort[] }>('/api/cascades/move', { from_node_id: from, to_node_id: to, exit_node_ids: chosen })
      setPorts(res.ports)
      onDone()
    } catch (err) {
      setError((err as Error).message)
    } finally {
      setBusy(false)
    }
  }

  if (ports) {
    return (
      <Modal open onClose={onClose} title={t('mc.done')} footer={<Button onClick={onClose}>{t('qc.close')}</Button>}>
        <p className="text-[13.5px] text-foreground">{t('qc.openPorts')}</p>
        <ul className="mt-3 grid gap-2 text-[13px]">
          {ports.map((p) => (
            <PortRow key={p.tag} node={p.node} address={p.address} port={p.port} network={p.network} />
          ))}
        </ul>
        <p className="hint mt-3">{t('mc.refresh')}</p>
      </Modal>
    )
  }

  return (
    <Modal
      open
      onClose={onClose}
      title={t('mc.title')}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" form="mc-form" loading={busy} disabled={!from || !targets.some((n) => n.id === to) || !chosen.length}>
            {t('mc.move')}
          </Button>
        </>
      }
    >
      <form id="mc-form" onSubmit={submit} className="grid gap-4">
        <p className="text-[13.5px] text-muted-foreground">{t('mc.desc')}</p>
        <ErrorNote error={error} />
        <Section label={t('mc.from')} hint={t('mc.fromHint')}>
          <Select
            value={from}
            onChange={(e) => {
              setFrom(Number(e.target.value))
              setPicked(null)
            }}
          >
            {sources.map((n) => (
              <option key={n.id} value={n.id}>
                {n.name} · {n.address}
              </option>
            ))}
          </Select>
        </Section>
        <Section label={t('mc.exits')} hint={t('mc.exitsHint')}>
          <Picks options={exits} value={chosen} onFlip={(id) => setPicked(chosen.includes(id) ? chosen.filter((x) => x !== id) : [...chosen, id])} />
        </Section>
        <Section label={t('mc.to')} hint={t('mc.toHint')}>
          <Select value={targets.some((n) => n.id === to) ? to : ''} onChange={(e) => setTo(Number(e.target.value))}>
            <option value="">—</option>
            {targets.map((n) => (
              <option key={n.id} value={n.id}>
                {n.name} · {n.address}
              </option>
            ))}
          </Select>
        </Section>
      </form>
    </Modal>
  )
}
