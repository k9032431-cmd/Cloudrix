import { useMemo, useState, type FormEvent } from 'react'
import { KeyRound, Pencil, Plus, Trash2 } from '../components/icons'
import { del, post, put } from '../lib/api'
import { useFetch } from '../lib/hooks'
import { useI18n } from '../lib/i18n'
import { useAuth } from '../lib/auth'
import { GB, formatBytes, formatDate } from '../lib/format'
import type { AppCode, AppPlan, Group } from '../lib/types'
import { Badge, Button, Card, Confirm, CopyButton, ErrorNote, Field, IconButton, Input, Modal, PageHeader, Segmented, Select, Skeleton, Table, Td, Th, cx } from '../components/ui'

interface CodeList {
  codes: AppCode[]
  total: number
  link_base: string
}

const PAGE = 50

// AppCodes: one-time codes for the Cloudrix VPN app. A code makes a new
// subscription, or adds its days when a customer already has one.
export default function AppCodes() {
  const { t, lang } = useI18n()
  const { admin } = useAuth()
  const sudo = admin?.role === 'sudo'
  const [tab, setTab] = useState<'unused' | 'used'>('unused')
  const [page, setPage] = useState(0)
  const { data, error, reload } = useFetch<CodeList>(`/api/app/codes?used=${tab === 'used' ? 1 : 0}&limit=${PAGE}&offset=${page * PAGE}`)
  const { data: plans, reload: reloadPlans } = useFetch<AppPlan[]>('/api/app/plans')
  const [creating, setCreating] = useState(false)
  const [editPlans, setEditPlans] = useState(false)
  const [created, setCreated] = useState<{ codes: AppCode[]; link_base: string } | null>(null)
  const [cancelling, setCancelling] = useState<AppCode | null>(null)
  const pages = Math.ceil((data?.total ?? 0) / PAGE)
  const used = tab === 'used'

  return (
    <>
      <PageHeader
        title={t('nav.appCodes')}
        subtitle={t('codes.subtitle')}
        actions={
          <>
            {sudo && (
              <Button variant="secondary" onClick={() => setEditPlans(true)} disabled={!plans}>
                <Pencil />
                {t('codes.plans')}
              </Button>
            )}
            <Button onClick={() => setCreating(true)} disabled={!plans}>
              <Plus />
              {t('codes.new')}
            </Button>
          </>
        }
      />
      <ErrorNote error={error} />
      {data?.link_base.startsWith('http://') && <p className="mb-4 rounded-lg bg-warning/15 p-3 text-sm text-warning">{t('codes.needHttps')}</p>}
      <Segmented
        id="codes-tab"
        className="mb-4 max-w-xs"
        value={tab}
        onChange={(v) => {
          setTab(v)
          setPage(0)
        }}
        options={[
          { value: 'unused', label: t('codes.unused') },
          { value: 'used', label: t('codes.used') },
        ]}
      />
      <Card>
        {data?.codes.length === 0 ? (
          <div className="empty">
            <span className="empty-icon">
              <KeyRound />
            </span>
            <h3>{t(used ? 'codes.emptyUsed' : 'codes.empty')}</h3>
          </div>
        ) : (
          <Table>
            <thead>
              <tr>
                <Th>{t('codes.code')}</Th>
                <Th>{t('codes.plan')}</Th>
                <Th className="hide-sm">{t(used ? 'codes.usedBy' : 'codes.note')}</Th>
                <Th className="hide-sm">{t(used ? 'codes.usedAt' : 'codes.validUntil')}</Th>
                {sudo && <Th className="hide-md">{t('users.createdBy')}</Th>}
                {!used && <Th className="w-24" />}
              </tr>
            </thead>
            <tbody>
              {!data && (
                <tr>
                  <td colSpan={6}>
                    <Skeleton className="h-5 w-full" />
                  </td>
                </tr>
              )}
              {data?.codes.map((c) => {
                const expired = !used && !!c.expires_at && new Date(c.expires_at).getTime() < Date.now()
                return (
                  <tr key={c.id}>
                    <Td>
                      <span className={cx('whitespace-nowrap font-mono text-[13px]', c.code && !expired ? 'text-foreground' : 'text-faint')}>{c.code || `•••• ${c.last4}`}</span>
                      {(c.username || c.note) && <div className="show-sm mt-0.5 max-w-[170px] truncate text-xs text-faint">{c.username || c.note}</div>}
                    </Td>
                    <Td className="text-muted-foreground">
                      {c.kind === 'user' ? (
                        <Badge tone="blue">{t(c.by_phone ? 'codes.move' : 'codes.forUser')}</Badge>
                      ) : (
                        <>
                          {c.plan || t('codes.days', { n: c.days })}
                          {c.data_limit > 0 && <span className="text-faint"> · {formatBytes(c.data_limit, 0)}</span>}
                        </>
                      )}
                    </Td>
                    <Td className="hide-sm max-w-[220px] truncate text-muted-foreground">{(used ? c.username : c.username || c.note) || '—'}</Td>
                    <Td className="hide-sm whitespace-nowrap text-muted-foreground">
                      {expired ? <span className="text-destructive">{t('codes.expired')}</span> : used ? formatDate(c.used_at, lang) : c.expires_at ? formatDate(c.expires_at, lang) : t('codes.noEnd')}
                    </Td>
                    {sudo && <Td className="hide-md text-muted-foreground">{c.admin_name}</Td>}
                    {!used && (
                      <Td>
                        <div className="flex justify-end gap-1">
                          {c.code && !expired && <CopyButton text={data.link_base + c.code} label={t('codes.link')} />}
                          <IconButton onClick={() => setCancelling(c)} aria-label={t('codes.cancel')}>
                            <Trash2 />
                          </IconButton>
                        </div>
                      </Td>
                    )}
                  </tr>
                )
              })}
            </tbody>
          </Table>
        )}
      </Card>
      {pages > 1 && (
        <div className="mt-4 flex items-center justify-center gap-3 text-sm text-muted-foreground">
          <Button variant="secondary" size="sm" disabled={page === 0} onClick={() => setPage(page - 1)}>
            ←
          </Button>
          <span className="tabular-nums">
            {page + 1} / {pages}
          </span>
          <Button variant="secondary" size="sm" disabled={page + 1 >= pages} onClick={() => setPage(page + 1)}>
            →
          </Button>
        </div>
      )}

      {creating && plans && (
        <CreateCodes
          plans={plans}
          onClose={() => setCreating(false)}
          onCreated={(r) => {
            setCreating(false)
            setCreated(r)
            setTab('unused')
            setPage(0)
            reload()
          }}
        />
      )}
      {editPlans && plans && (
        <EditPlans
          plans={plans}
          onClose={() => setEditPlans(false)}
          onSaved={() => {
            setEditPlans(false)
            reloadPlans()
          }}
        />
      )}
      {created && <CreatedCodes {...created} onClose={() => setCreated(null)} />}
      <Confirm
        open={!!cancelling}
        onClose={() => setCancelling(null)}
        title={t('codes.cancel')}
        message={t('codes.cancelConfirm', { code: cancelling?.code || cancelling?.last4 || '' })}
        onConfirm={async () => {
          await del(`/api/app/codes/${cancelling!.id}`)
          reload()
        }}
      />
    </>
  )
}

function CreateCodes({ plans, onClose, onCreated }: { plans: AppPlan[]; onClose: () => void; onCreated: (r: { codes: AppCode[]; link_base: string }) => void }) {
  const { t } = useI18n()
  const { admin } = useAuth()
  const { data: groups } = useFetch<Group[]>('/api/groups')
  const active = useMemo(() => (groups ?? []).filter((g) => !g.disabled), [groups])
  const [plan, setPlan] = useState(Math.min(1, plans.length - 1))
  const [picked, setPicked] = useState<number[] | null>(null)
  const [count, setCount] = useState('1')
  const [valid, setValid] = useState('0')
  const [note, setNote] = useState('')
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const groupIDs = picked ?? active.map((g) => g.id)
  const p = plans[plan]
  const cap = admin && admin.role !== 'sudo' ? admin.max_user_data : 0
  // resellers with a traffic cap cannot give unlimited traffic
  const dataLimit = cap > 0 && (p.data_limit === 0 || p.data_limit > cap) ? cap : p.data_limit

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    if (active.length > 0 && groupIDs.length === 0) return setError(t('users.pickGroup'))
    setBusy(true)
    setError(null)
    try {
      onCreated(
        await post('/api/app/codes', { plan: p.name, days: p.days, data_limit: dataLimit, group_ids: groupIDs, count: Number(count), valid_days: Number(valid), note }),
      )
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      title={t('codes.new')}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" form="codes-form" loading={busy} disabled={!groups}>
            {t('common.create')}
          </Button>
        </>
      }
    >
      <form id="codes-form" onSubmit={submit} className="grid gap-4">
        <ErrorNote error={error} />
        <Field label={t('codes.plan')} hint={dataLimit > 0 ? t('codes.traffic', { size: formatBytes(dataLimit, 0) }) : t('codes.unlimited')}>
          <Select value={plan} onChange={(e) => setPlan(Number(e.target.value))}>
            {plans.map((x, i) => (
              <option key={i} value={i}>
                {[x.name, t('codes.days', { n: x.days }), x.price].filter(Boolean).join(' · ')}
              </option>
            ))}
          </Select>
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('codes.count')}>
            <Input type="number" min={1} max={100} required value={count} onChange={(e) => setCount(e.target.value)} />
          </Field>
          <Field label={t('codes.validDays')} hint={t('codes.validDaysHint')}>
            <Input type="number" min={0} max={3650} required value={valid} onChange={(e) => setValid(e.target.value)} />
          </Field>
        </div>
        {active.length > 1 && (
          <Field label={t('nav.groups')}>
            <div className="flex flex-wrap gap-1.5">
              {active.map((g) => {
                const on = groupIDs.includes(g.id)
                return (
                  <button
                    type="button"
                    key={g.id}
                    aria-pressed={on}
                    onClick={() => setPicked(on ? groupIDs.filter((x) => x !== g.id) : [...groupIDs, g.id])}
                    className={cx('rounded-lg px-3 py-1.5 text-[13px] ring-1 ring-inset transition-colors', on ? 'bg-primary/10 text-foreground ring-primary/40' : 'text-muted-foreground ring-border hover:bg-muted/60')}
                  >
                    {on && '✓ '}
                    {g.name}
                  </button>
                )
              })}
            </div>
          </Field>
        )}
        <Field label={t('codes.note')} hint={t('codes.noteHint')}>
          <Input value={note} maxLength={200} onChange={(e) => setNote(e.target.value)} />
        </Field>
      </form>
    </Modal>
  )
}

function CreatedCodes({ codes, link_base, onClose }: { codes: AppCode[]; link_base: string; onClose: () => void }) {
  const { t } = useI18n()
  return (
    <Modal open onClose={onClose} title={t('codes.ready')} footer={<Button onClick={onClose}>{t('common.close')}</Button>}>
      <p className="mb-4 text-sm text-muted-foreground">{t('codes.sendHint')}</p>
      {codes.length > 1 && (
        <div className="mb-3">
          <CopyButton text={codes.map((c) => link_base + c.code).join('\n')} label={t('codes.copyAll')} />
        </div>
      )}
      <div className="max-h-[50vh] space-y-2 overflow-y-auto">
        {codes.map((c) => (
          <div key={c.id} className="flex items-center gap-2 rounded-lg bg-muted/60 p-2 pl-3">
            <code className="min-w-0 flex-1 truncate text-sm text-foreground">{c.code}</code>
            <CopyButton text={link_base + c.code} label={t('codes.link')} />
          </div>
        ))}
      </div>
    </Modal>
  )
}

type PlanRow = { name: string; days: string; gb: string; price: string }

function EditPlans({ plans, onClose, onSaved }: { plans: AppPlan[]; onClose: () => void; onSaved: () => void }) {
  const { t } = useI18n()
  const [rows, setRows] = useState<PlanRow[]>(() => plans.map((p) => ({ name: p.name, days: String(p.days), gb: String(p.data_limit / GB), price: p.price })))
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const set = (i: number, patch: Partial<PlanRow>) => setRows(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)))

  const submit = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setError(null)
    try {
      await put('/api/app/plans', rows.map((r) => ({ name: r.name, days: Number(r.days), data_limit: Math.round(Number(r.gb) * GB), price: r.price })))
      onSaved()
    } catch (err) {
      setError((err as Error).message)
      setBusy(false)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={t('codes.plans')}
      footer={
        <>
          <Button variant="secondary" onClick={onClose}>
            {t('common.cancel')}
          </Button>
          <Button type="submit" form="plans-form" loading={busy}>
            {t('common.save')}
          </Button>
        </>
      }
    >
      <form id="plans-form" onSubmit={submit} className="grid gap-4">
        <ErrorNote error={error} />
        <p className="text-sm text-muted-foreground">{t('codes.plansHint')}</p>
        {rows.map((r, i) => (
          <div key={i} className="grid grid-cols-2 items-end gap-2 rounded-lg bg-muted/60 p-3 sm:grid-cols-[2fr_1fr_1fr_1fr_auto]">
            <Field label={t('codes.planName')}>
              <Input required maxLength={40} value={r.name} onChange={(e) => set(i, { name: e.target.value })} />
            </Field>
            <Field label={t('codes.planDays')}>
              <Input type="number" required min={1} max={3650} value={r.days} onChange={(e) => set(i, { days: e.target.value })} />
            </Field>
            <Field label={t('codes.planGB')}>
              <Input type="number" required min={0} step="any" value={r.gb} onChange={(e) => set(i, { gb: e.target.value })} />
            </Field>
            <Field label={t('codes.planPrice')}>
              <Input maxLength={20} value={r.price} onChange={(e) => set(i, { price: e.target.value })} />
            </Field>
            <IconButton disabled={rows.length === 1} onClick={() => setRows(rows.filter((_, j) => j !== i))} aria-label={t('common.delete')}>
              <Trash2 />
            </IconButton>
          </div>
        ))}
        {rows.length < 20 && (
          <Button type="button" variant="secondary" onClick={() => setRows([...rows, { name: '', days: '30', gb: '0', price: '' }])}>
            <Plus />
            {t('codes.addPlan')}
          </Button>
        )}
      </form>
    </Modal>
  )
}
