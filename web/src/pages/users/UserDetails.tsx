import { useEffect, useState } from 'react'
import { motion } from 'framer-motion'
import { CloudUpload, ExternalLink, KeyRound, ShieldCheck, Pencil, RotateCcw, Smartphone, Trash2 } from '../../components/icons'
import { del, get, post } from '../../lib/api'
import { useFetch } from '../../lib/hooks'
import { useI18n } from '../../lib/i18n'
import { useAuth } from '../../lib/auth'
import { formatBytes, formatDate, relativeTime } from '../../lib/format'
import type { DailyTraffic, Device, User, UserDrive } from '../../lib/types'
import { Button, Confirm, CopyButton, ErrorNote, IconButton, Modal, ProgressBar, QR, cx, Segmented, Skeleton } from '../../components/ui'
import { UserPresenceBadge } from '../../components/StatusBadge'
import { TrafficChart } from '../Dashboard'
import AppCard from './AppCard'

type Tab = 'sub' | 'links' | 'devices' | 'app'

interface SubInfo {
  url: string
  mirror_url?: string
  links: string[]
  gdrive: UserDrive
}

export default function UserDetails({
  user,
  onClose,
  onEdit,
  onChanged,
}: {
  user: User
  onClose: () => void
  onEdit: () => void
  onChanged: (u: User | null) => void
}) {
  const { t, lang } = useI18n()
  const [tab, setTab] = useState<Tab>(user.app_only ? 'app' : 'sub')
  const [confirm, setConfirm] = useState<'delete' | 'revoke' | null>(null)
  const [error, setError] = useState<string | null>(null)
  const { data: sub, reload: reloadSub } = useFetch<SubInfo>(`/api/users/${user.id}/subscription?v=${user.sub_token}`)
  const { data: traffic } = useFetch<DailyTraffic[]>(`/api/users/${user.id}/traffic?days=14`)
  const devices = useFetch<Device[]>(tab === 'devices' ? `/api/users/${user.id}/devices` : null)

  const act = async (fn: () => Promise<User | null>) => {
    setError(null)
    try {
      onChanged(await fn())
    } catch (e) {
      setError((e as Error).message)
    }
  }

  return (
    <Modal
      open
      onClose={onClose}
      wide
      title={
        <span className="flex items-center gap-3">
          {user.username}
          <UserPresenceBadge user={user} detail />
        </span>
      }
      footer={
        <div className="flex w-full flex-wrap gap-2">
          <Button variant="secondary" size="sm" onClick={() => act(() => post<User>(`/api/users/${user.id}/reset-traffic`))}>
            <RotateCcw className="h-3.5 w-3.5" />
            {t('users.resetTraffic')}
          </Button>
          <Button variant="secondary" size="sm" onClick={() => setConfirm('revoke')}>
            <KeyRound className="h-3.5 w-3.5" />
            {t('users.revoke')}
          </Button>
          <Button variant="danger" size="sm" onClick={() => setConfirm('delete')}>
            <Trash2 className="h-3.5 w-3.5" />
            {t('common.delete')}
          </Button>
          <Button size="sm" className="ml-auto" onClick={onEdit}>
            <Pencil className="h-3.5 w-3.5" />
            {t('common.edit')}
          </Button>
        </div>
      }
    >
      <ErrorNote error={error} />
      <div className="mb-5 grid gap-4 sm:grid-cols-3">
        <Info label={t('users.usage')}>
          <div className="mb-1.5 tabular-nums">
            {formatBytes(user.used_traffic)} <span className="text-faint">/ {user.data_limit ? formatBytes(user.data_limit) : '∞'}</span>
          </div>
          <ProgressBar value={user.used_traffic} max={user.data_limit} />
        </Info>
        <Info label={t('users.expire')}>{user.expire_at ? formatDate(user.expire_at, lang) : '∞'}</Info>
        <Info label={t('users.lifetime')}>{formatBytes(user.lifetime_used)}</Info>
        <Info label={t('users.online')}>{relativeTime(user.online_at, lang)}</Info>
        {(user.device_limit > 0 || (user.online_ips?.length ?? 0) > 0) && (
          <Info label={t('users.devicesOnline')}>
            <span className={cx('tabular-nums', user.device_limit > 0 && (user.online_ips?.length ?? 0) > user.device_limit && 'text-destructive')}>
              {user.online_ips?.length ?? 0}
              {user.device_limit > 0 && <span className="text-faint"> / {user.device_limit}</span>}
            </span>
            {user.online_ips && user.online_ips.length > 0 && <div className="truncate font-mono text-xs text-faint">{user.online_ips.join(', ')}</div>}
            {user.kicked_ips && user.kicked_ips.length > 0 && (
              <div className="truncate text-xs text-destructive" title={t('users.kickedHint')}>
                {t('users.kicked')}: <span className="font-mono">{user.kicked_ips.join(', ')}</span>
              </div>
            )}
          </Info>
        )}
        <Info label={t('users.lastSub')}>
          {relativeTime(user.sub_updated_at, lang)}
          {user.sub_user_agent && <div className="truncate text-xs text-faint">{user.sub_user_agent}</div>}
        </Info>
        <Info label={t('users.created')}>{formatDate(user.created_at, lang)}</Info>
        {user.admin_name && <Info label={t('users.createdBy')}>{user.admin_name}</Info>}
      </div>

      {traffic && traffic.length > 0 && (
        <div className="mb-5">
          <TrafficChart data={traffic} days={14} />
        </div>
      )}

      <div className="mb-4 flex gap-0.5 overflow-x-auto border-b border-border sm:gap-1">
        {(user.app_only ? (['app'] as const) : (['sub', 'links', 'devices', 'app'] as const)).map((k) => (
          <button
            key={k}
            onClick={() => setTab(k)}
            className={cx(
              'relative shrink-0 whitespace-nowrap px-2 py-2 text-[12.5px] font-medium transition-colors min-[400px]:px-2.5 min-[400px]:text-[13px] sm:px-3 sm:text-sm',
              tab === k ? 'text-foreground' : 'text-muted-foreground hover:text-foreground',
            )}
          >
            {k === 'sub' ? t('users.subscription') : k === 'links' ? `${t('users.links')} (${sub?.links.length ?? 0})` : k === 'app' ? t('userApp.tab') : t('users.devices')}
            {tab === k && (
              <motion.span
                layoutId="user-tab-underline"
                className="absolute inset-x-1 -bottom-px h-0.5 rounded-full bg-primary"
                transition={{ type: 'spring', stiffness: 500, damping: 38 }}
              />
            )}
          </button>
        ))}
      </div>

      <motion.div key={tab} initial={{ opacity: 0, y: 6 }} animate={{ opacity: 1, y: 0 }} transition={{ duration: 0.25 }}>
      {tab === 'sub' && sub && <SubscriptionLinks user={user} sub={sub} onDriveChanged={reloadSub} />}

      {tab === 'links' && (
        <div className="space-y-2">
          {sub?.links.map((l, i) => (
            <div key={i} className="flex items-center gap-2 rounded-lg bg-muted/60 p-2">
              <code className="min-w-0 flex-1 truncate text-xs text-muted-foreground">{l}</code>
              <CopyButton text={l} />
            </div>
          ))}
        </div>
      )}

      {tab === 'app' && (
        <AppCard
          user={user}
          onChanged={(u) => {
            setTab('sub')
            onChanged(u)
          }}
        />
      )}

      {tab === 'devices' && (
        <div className="space-y-2">
          {devices.data && (
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-faint">
              <span>
                {t('users.devicesBound', { n: devices.data.filter((d) => !d.no_hwid).length })}
                {user.device_limit > 0 && ` / ${user.device_limit}`}
                {' · '}
                {t('users.devicesOnlineNow', { n: devices.data.filter((d) => d.online).length })}
              </span>
              {user.device_limit > 0 && devices.data.filter((d) => !d.no_hwid).length >= user.device_limit && <span className="text-warning">{t('users.devicesFull')}</span>}
            </div>
          )}
          {devices.data?.length === 0 && <p className="py-6 text-center text-sm text-faint">{t('users.noDevices')}</p>}
          {devices.data?.map((d) => (
            <div key={d.hwid} className="flex items-start gap-3 rounded-lg bg-muted/60 p-3">
              <span className="relative mt-0.5 shrink-0">
                <Smartphone className={cx('h-4 w-4', d.online ? 'text-success' : 'text-faint')} />
                {d.online && <span className="absolute -right-0.5 -top-0.5 h-2 w-2 rounded-full bg-success ring-2 ring-card" />}
              </span>
              <div className="min-w-0 flex-1 space-y-0.5 text-sm">
                <div className="flex flex-wrap items-center gap-x-2">
                  <span className="truncate font-medium text-foreground">
                    {d.no_hwid ? appName(d.user_agent) : d.device_model || d.platform || t('users.deviceUnknown')}
                  </span>
                  <span className={cx('rounded px-1.5 py-px text-[11px] font-medium', d.online ? 'bg-success/15 text-success' : 'bg-muted text-faint')}>
                    {d.online ? t('users.deviceOnline') : t('users.deviceOffline')}
                  </span>
                  {d.no_hwid && (
                    <span className="rounded bg-warning/15 px-1.5 py-px text-[11px] font-medium text-warning" title={t('users.deviceNoHwidHint')}>
                      {t('users.deviceNoHwid')}
                    </span>
                  )}
                </div>
                {(d.platform || d.os_version) && <div className="truncate text-xs text-muted-foreground">{[d.platform, d.os_version].filter(Boolean).join(' ')}</div>}
                {d.user_agent && <div className="truncate text-xs text-faint">{t('users.deviceApp')}: {d.user_agent}</div>}
                <div className="text-xs text-faint">
                  {t('users.deviceLastSeen')}: {relativeTime(d.last_seen, lang)} · {t('users.deviceFirstSeen')}: {formatDate(d.first_seen, lang)}
                </div>
                {d.ip && <div className="truncate font-mono text-xs text-faint">IP {d.ip}</div>}
                {!d.no_hwid && <div className="truncate font-mono text-[11px] text-faint/70" title="HWID">ID {d.hwid}</div>}
              </div>
              <IconButton
                aria-label="remove device"
                onClick={async () => {
                  await del(`/api/users/${user.id}/devices?hwid=${encodeURIComponent(d.hwid)}`)
                  devices.reload()
                }}
              >
                <Trash2 className="h-4 w-4" />
              </IconButton>
            </div>
          ))}
        </div>
      )}
      </motion.div>

      <Confirm
        open={confirm === 'delete'}
        onClose={() => setConfirm(null)}
        title={t('common.delete')}
        message={t('common.confirmDelete', { name: user.username })}
        onConfirm={() => act(async () => (await del(`/api/users/${user.id}`), null))}
      />
      <Confirm
        open={confirm === 'revoke'}
        onClose={() => setConfirm(null)}
        title={t('users.revoke')}
        message={t('users.revokeConfirm')}
        onConfirm={() => act(() => post<User>(`/api/users/${user.id}/revoke`))}
      />
    </Modal>
  )
}

function Info({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="min-w-0">
      <div className="mb-1 text-xs text-muted-foreground">{label}</div>
      <div className="text-sm font-medium text-foreground">{children}</div>
    </div>
  )
}

// SubscriptionLinks shows the regular subscription URL and, next to it, the
// backup Google Drive link (www.googleapis.com/drive/v3/files/…?key=…&alt=media).
function SubscriptionLinks({ user, sub, onDriveChanged }: { user: User; sub: SubInfo; onDriveChanged: () => void }) {
  const { t, lang } = useI18n()
  const { admin } = useAuth()
  const [kind, setKind] = useState<'direct' | 'mirror' | 'gdrive' | 'happ'>(sub.mirror_url ? 'mirror' : 'direct')
  const [busy, setBusy] = useState(false)
  const [error, setError] = useState<string | null>(null)
  const drive = sub.gdrive
  const encrypt = kind === 'happ'
  const plain = kind === 'gdrive' ? drive.url : kind === 'mirror' ? sub.mirror_url : sub.url
  // Encrypted Happ link: the app hides the address and every key inside.
  const [happ, setHapp] = useState<string | null>(null)
  useEffect(() => {
    if (!encrypt || happ) return
    let stale = false
    // Through the mirror when there is one: the panel's domain may be blocked.
    get<{ link: string }>(`/api/users/${user.id}/happ-link?kind=${sub.mirror_url ? 'mirror' : 'direct'}`)
      .then((r) => !stale && setHapp(r.link))
      .catch((e) => !stale && setError((e as Error).message))
    return () => {
      stale = true
    }
  }, [encrypt, user.id, happ, sub.mirror_url])
  const url = encrypt ? happ ?? '' : plain

  const createDrive = async () => {
    setBusy(true)
    setError(null)
    try {
      await post(`/api/users/${user.id}/gdrive`)
      onDriveChanged()
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div>
      <Segmented
        id="sub-kind"
        className="mb-4"
        value={kind}
        onChange={setKind}
        options={[
          { value: 'direct', label: t('sub.kind.direct') },
          ...(sub.mirror_url ? [{ value: 'mirror' as const, label: t('sub.kind.mirror') }] : []),
          {
            value: 'gdrive',
            label: (
              <>
                <CloudUpload className="h-3.5 w-3.5" />
                {t('sub.kind.gdrive')}
              </>
            ),
          },
          {
            value: 'happ',
            label: (
              <>
                <ShieldCheck className="h-3.5 w-3.5" />
                {t('sub.kind.happ')}
              </>
            ),
          },
        ]}
      />

      {encrypt && <p className="mb-3 text-xs text-muted-foreground">{t('sub.encryptedHint')}</p>}
      {kind === 'gdrive' && <p className="mb-3 text-xs text-muted-foreground">{t('sub.gdriveHint')}</p>}
      {kind === 'mirror' && <p className="mb-3 text-xs text-muted-foreground">{t('sub.mirrorHint')}</p>}
      <ErrorNote error={error ?? (kind === 'gdrive' ? drive.error ?? null : null)} />

      {encrypt && !url ? (
        <Skeleton className="h-[180px] w-full" />
      ) : url ? (
        <div className="flex flex-col items-center gap-4 sm:flex-row sm:items-start">
          <QR value={url} size={180} />
          <div className="min-w-0 flex-1 space-y-3">
            <code className="block break-all rounded-lg bg-muted/60 p-3 text-xs text-foreground">{url}</code>
            <div className="flex flex-wrap items-center gap-2">
              <CopyButton text={url} />
              {!encrypt && (
                <a href={url} target="_blank" rel="noreferrer" className="btn btn-outline btn-sm btn-icon" aria-label="open">
                  <ExternalLink />
                </a>
              )}
              {kind === 'gdrive' && drive.synced_at && (
                <span className="text-xs text-faint">
                  {t('sub.gdriveSynced')}: {relativeTime(drive.synced_at, lang)}
                </span>
              )}
            </div>
          </div>
        </div>
      ) : !drive.available ? (
        <p className="rounded-lg bg-muted/60 p-4 text-sm text-muted-foreground">
          {admin?.role === 'sudo' ? t('sub.gdriveNotSetUp') : t('sub.gdriveNotSetUpAdmin')}
        </p>
      ) : (
        <Button onClick={createDrive} loading={busy}>
          <CloudUpload className="h-4 w-4" />
          {t('sub.gdriveCreate')}
        </Button>
      )}
    </div>
  )
}

// appName is the app part of a User-Agent ("V2Box/1.4 (iOS)" → "V2Box 1.4").
function appName(ua: string) {
  const first = ua.split(/[\s(;]/)[0] || ua
  return first.replace('/', ' ')
}
