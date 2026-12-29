import { useState } from 'react'
import { Smartphone } from '../../components/icons'
import { del, post } from '../../lib/api'
import { useFetch } from '../../lib/hooks'
import { useI18n } from '../../lib/i18n'
import { formatDate, relativeTime } from '../../lib/format'
import type { AppPhone, User } from '../../lib/types'
import { Button, Confirm, CopyButton, ErrorNote } from '../../components/ui'

// AppCard ties a user to the Cloudrix VPN app: a one-time code brings the
// user in or moves them to another phone.
export default function AppCard({ user, onChanged }: { user: User; onChanged: (u: User) => void }) {
  const { t, lang } = useI18n()
  const { data } = useFetch<{ app_only: boolean; phone: AppPhone | null }>(`/api/users/${user.id}/app?v=${user.sub_token}`)
  const [code, setCode] = useState<{ code: string; link: string; expires_at: string } | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [busy, setBusy] = useState(false)
  const [releasing, setReleasing] = useState(false)
  const phone = data?.phone

  const create = async () => {
    setBusy(true)
    setError(null)
    try {
      setCode(await post(`/api/users/${user.id}/app/code`))
    } catch (e) {
      setError((e as Error).message)
    } finally {
      setBusy(false)
    }
  }

  return (
    <div className="space-y-3">
      <ErrorNote error={error} />
      {phone && (
        <div className="flex items-start gap-3 rounded-lg bg-muted/60 p-3">
          <Smartphone className="mt-0.5 h-4 w-4 shrink-0 text-faint" />
          <div className="min-w-0 space-y-0.5 text-sm">
            <div className="truncate font-medium text-foreground">{phone.model || 'Android'}</div>
            {phone.os && <div className="text-xs text-muted-foreground">Android {phone.os}</div>}
            <div className="text-xs text-faint">
              {t('users.deviceLastSeen')}: {relativeTime(phone.last_seen, lang)} · {t('users.deviceFirstSeen')}: {formatDate(phone.created_at, lang)}
            </div>
            {phone.ip && <div className="truncate font-mono text-xs text-faint">IP {phone.ip}</div>}
          </div>
        </div>
      )}
      <p className="text-sm text-muted-foreground">{t(user.app_only ? 'userApp.moveHint' : 'userApp.joinHint')}</p>
      {code ? (
        <div className="space-y-2 rounded-lg bg-muted/60 p-3">
          <code className="block text-base text-foreground">{code.code}</code>
          <div className="flex flex-wrap items-center gap-2">
            <CopyButton text={code.link} label={t('codes.link')} />
            <span className="text-xs text-faint">
              {t('codes.validUntil')}: {formatDate(code.expires_at, lang)}
            </span>
          </div>
        </div>
      ) : (
        <Button onClick={create} loading={busy}>
          <Smartphone />
          {t(user.app_only ? 'userApp.move' : 'userApp.join')}
        </Button>
      )}
      {user.app_only && (
        <div>
          <Button variant="secondary" size="sm" onClick={() => setReleasing(true)}>
            {t('userApp.release')}
          </Button>
        </div>
      )}
      <Confirm
        open={releasing}
        onClose={() => setReleasing(false)}
        title={t('userApp.release')}
        message={t('userApp.releaseConfirm')}
        onConfirm={async () => {
          try {
            onChanged(await del<User>(`/api/users/${user.id}/app`))
          } catch (e) {
            setError((e as Error).message)
          }
        }}
      />
    </div>
  )
}
