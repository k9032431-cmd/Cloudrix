import { useState } from 'react'
import { post } from '../../lib/api'
import { useFetch } from '../../lib/hooks'
import { useI18n } from '../../lib/i18n'
import type { Node } from '../../lib/types'
import { Button, CopyButton, ErrorNote, Modal, Skeleton } from '../../components/ui'
import { useToast } from '../../components/toast'

interface Removal {
  inbounds: string[]
  hosts: string[]
  cores: string[]
}

// RemoveNodes deletes nodes after showing what goes from the panel with them.
export function RemoveNodes({ nodes, onClose, onDone }: { nodes: Node[]; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n()
  const toast = useToast()
  const ids = nodes.map((n) => n.id)
  const { data, error } = useFetch<Removal>(`/api/nodes/removal?ids=${ids.join()}`)
  const [failed, setFailed] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const lists = data ? (['inbounds', 'hosts', 'cores'] as const).filter((k) => data[k].length > 0) : []

  const submit = async () => {
    setBusy(true)
    setFailed(null)
    try {
      const res = await post<{ affected: number }>('/api/nodes/bulk', { ids, action: 'delete' })
      toast(t('rn.done', { n: res.affected }), 'success')
      onClose()
    } catch (e) {
      setFailed((e as Error).message)
      setBusy(false)
    }
    onDone()
  }

  return (
    <Modal
      open
      onClose={onClose}
      title={t('common.delete')}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button variant="danger" loading={busy} disabled={!data} onClick={submit}>
            {t('common.delete')}
          </Button>
        </>
      }
    >
      <div className="grid gap-4 text-[13.5px]">
        <ErrorNote error={failed ?? error} />
        <p className="font-medium text-foreground">{nodes.map((n) => `${n.name} (${n.address})`).join(', ')}</p>
        <p className="text-muted-foreground">{t('rn.desc')}</p>
        {!data && !error && <Skeleton className="h-14 w-full" />}
        {data && lists.length === 0 && <p className="text-foreground">{t('rn.none')}</p>}
        {data &&
          lists.map((k) => (
            <div key={k}>
              <p className="font-medium text-foreground">
                {t(`rn.${k}`)} ({data[k].length})
              </p>
              <ul className="mt-1 max-h-36 overflow-y-auto break-words text-muted-foreground">
                {data[k].map((name, i) => (
                  <li key={i}>{name}</li>
                ))}
              </ul>
            </div>
          ))}
        <p className="hint">{t('rn.keep')}</p>
        <div>
          <p className="hint">{t('rn.server')}</p>
          <div className="mt-1.5 flex flex-wrap items-center gap-2">
            <code className="break-all font-mono text-xs text-foreground">cloudrix-manager node-uninstall</code>
            <CopyButton text="cloudrix-manager node-uninstall" />
          </div>
        </div>
      </div>
    </Modal>
  )
}
