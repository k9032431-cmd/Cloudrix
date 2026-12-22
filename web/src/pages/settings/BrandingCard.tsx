import { useEffect, useRef, useState, type FormEvent } from 'react'
import { Gauge, Info, MessageSquareText, MoreHorizontal, RefreshCw } from '../../components/icons'
import { put } from '../../lib/api'
import { useFetch } from '../../lib/hooks'
import { useI18n } from '../../lib/i18n'
import type { Branding } from '../../lib/types'
import { Button, Card, CopyButton, ErrorNote, Field, Input, Select, Textarea, Toggle } from '../../components/ui'

const VARIABLES = ['USERNAME', 'NOTE', 'EXPIRE_DATE', 'DAYS_LEFT', 'DATA_LEFT', 'DATA_USED', 'DATA_LIMIT', 'STATUS'] as const

// Sample user for the preview; matches the server-side formatting.
const SAMPLE: Record<(typeof VARIABLES)[number], string> = {
  USERNAME: 'alice',
  NOTE: 'VIP User',
  EXPIRE_DATE: '29.10.2026',
  DAYS_LEFT: '19',
  DATA_LEFT: '249.2 GB',
  DATA_USED: '846.1 MB',
  DATA_LIMIT: '250.0 GB',
  STATUS: 'active',
}

const render = (text: string) => VARIABLES.reduce((s, v) => s.split(`{${v}}`).join(SAMPLE[v]), text).trim()

export default function BrandingCard() {
  const { t } = useI18n()
  const { data, error } = useFetch<Branding>('/api/settings/subscription')
  const [form, setForm] = useState<Branding | null>(null)
  const [busy, setBusy] = useState(false)
  const [note, setNote] = useState<{ ok: boolean; text: string } | null>(null)
  const area = useRef<HTMLTextAreaElement>(null)

  useEffect(() => {
    if (data) setForm(data)
  }, [data])

  if (!form) return <ErrorNote error={error} />

  const insert = (v: string) => {
    const el = area.current
    const token = `{${v}}`
    const start = el?.selectionStart ?? form.announce.length
    const end = el?.selectionEnd ?? form.announce.length
    const next = form.announce.slice(0, start) + token + form.announce.slice(end)
    setForm({ ...form, announce: next })
    requestAnimationFrame(() => {
      el?.focus()
      el?.setSelectionRange(start + token.length, start + token.length)
    })
  }

  const save = async (e: FormEvent) => {
    e.preventDefault()
    setBusy(true)
    setNote(null)
    try {
      setForm(await put<Branding>('/api/settings/subscription', form))
      setNote({ ok: true, text: t('common.saved') })
    } catch (err) {
      setNote({ ok: false, text: (err as Error).message })
    } finally {
      setBusy(false)
    }
  }

  const preview = render(form.announce)
  return (
    <Card className="mb-6 p-6">
      <div className="mb-4 flex items-center gap-3">
        <div className="flex h-11 w-11 items-center justify-center rounded-lg border border-border text-muted-foreground">
          <MessageSquareText className="h-5 w-5" />
        </div>
        <h2 className="font-semibold text-foreground">{t('br.title')}</h2>
      </div>
      <p className="mb-5 max-w-3xl text-sm text-muted-foreground">{t('br.desc')}</p>
      {note && (
        <div
          className={
            'mb-4 rounded-lg px-3 py-2 text-sm ' +
            (note.ok ? 'bg-success/10 text-success' : 'bg-destructive/10 text-destructive')
          }
        >
          {note.text}
        </div>
      )}

      <div className="grid gap-6 lg:grid-cols-[1fr_360px]">
        <form onSubmit={save} className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-[1fr_200px]">
            <Field label={t('br.name')}>
              <Input value={form.title} maxLength={64} onChange={(e) => setForm({ ...form, title: e.target.value })} required />
            </Field>
            <Field label={t('br.interval')}>
              <Input type="number" min={1} max={168} value={form.update_hours} onChange={(e) => setForm({ ...form, update_hours: Number(e.target.value) })} />
            </Field>
          </div>

          <Field
            label={t('br.announce')}
            hint={
              <span className="flex flex-wrap items-center justify-between gap-2">
                <span>{t('br.announceHint')}</span>
                <span className={preview.length > 200 ? 'text-warning' : ''}>{t('br.chars', { n: preview.length })}</span>
              </span>
            }
          >
            <Textarea
              ref={area}
              rows={7}
              maxLength={1000}
              value={form.announce}
              onChange={(e) => setForm({ ...form, announce: e.target.value })}
              placeholder={'✦ VIP COREX ✦\n⚡ Your Exclusive Connection\n👤 Username: {USERNAME}\n📅 Expires: {EXPIRE_DATE}'}
              className="font-mono text-xs"
            />
          </Field>
          <div className="flex flex-wrap gap-1.5">
            {VARIABLES.map((v) => (
              <button
                type="button"
                key={v}
                onClick={() => insert(v)}
                title={t(`br.var.${v}`)}
                className="rounded-md bg-muted px-2 py-1 font-mono text-[11px] text-foreground transition-colors hover:bg-accent hover:text-foreground"
              >
                {`{${v}}`} <span className="font-sans text-faint">· {t(`br.var.${v}`)}</span>
              </button>
            ))}
          </div>

          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('br.support')} hint={t('br.supportHint')}>
              <Input value={form.support_url} onChange={(e) => setForm({ ...form, support_url: e.target.value })} placeholder="https://t.me/…" />
            </Field>
            <Field label={t('br.web')}>
              <Input value={form.web_page_url} onChange={(e) => setForm({ ...form, web_page_url: e.target.value })} placeholder="https://…" />
            </Field>
          </div>
          <div className="grid gap-3 rounded-card border border-border p-4">
            <div>
              <div className="text-[13.5px] font-semibold text-foreground">{t('br.protectTitle')}</div>
              <p className="hint mt-0.5">{t('br.protectDesc')}</p>
            </div>
            <Toggle checked={form.happ_only} onChange={(v) => setForm({ ...form, happ_only: v })} label={t('br.happOnly')} />
            <p className="hint -mt-1 pl-12">{t('br.happOnlyHint')}</p>
            <Toggle checked={form.strict_hwid} onChange={(v) => setForm({ ...form, strict_hwid: v })} label={t('br.strictHwid')} />
            <p className="hint -mt-1 pl-12">{t('br.strictHwidHint')}</p>
            <Toggle checked={!!form.hide_offline} onChange={(v) => setForm({ ...form, hide_offline: v })} label={t('br.hideOffline')} />
            <p className="hint -mt-1 pl-12">{t('br.hideOfflineHint')}</p>
            <Field label={t('br.mirrorUrl')} hint={t('br.mirrorUrlHint')}>
              <Input value={form.mirror_url ?? ''} onChange={(e) => setForm({ ...form, mirror_url: e.target.value.trim() })} placeholder="https://sub.example.com" />
            </Field>
            {form.mirror_url && form.mirror_secret && (
              <Field label={t('br.mirrorSecret')} hint={t('br.mirrorSecretHint')}>
                <div className="flex items-center gap-2">
                  <Input readOnly value={form.mirror_secret} className="font-mono text-xs" />
                  <CopyButton text={form.mirror_secret} />
                </div>
              </Field>
            )}
            <Field label={t('br.providerId')} hint={t('br.providerIdHint')}>
              <Input value={form.provider_id} onChange={(e) => setForm({ ...form, provider_id: e.target.value.trim() })} placeholder="happ-proxy.com → Provider ID" />
            </Field>
            <div className={form.provider_id ? 'grid gap-3' : 'pointer-events-none grid gap-3 opacity-50'}>
              <Toggle checked={form.hide_settings} onChange={(v) => setForm({ ...form, hide_settings: v })} label={t('br.hideSettings')} />
              <Toggle checked={form.always_hwid} onChange={(v) => setForm({ ...form, always_hwid: v })} label={t('br.alwaysHwid')} />
              <div className="grid gap-4 sm:grid-cols-2">
                <Field label={t('br.pingType')} hint={t('br.pingTypeHint')}>
                  <Select value={form.ping_type ?? ''} onChange={(e) => setForm({ ...form, ping_type: e.target.value as Branding['ping_type'] })}>
                    <option value="">{t('br.pingDefault')}</option>
                    <option value="proxy">Proxy (GET)</option>
                    <option value="proxy-head">Proxy (HEAD)</option>
                    <option value="tcp">TCP</option>
                    <option value="icmp">ICMP</option>
                  </Select>
                </Field>
                <Field label={t('br.pingMode')} hint={t('br.pingModeHint')}>
                  <Select value={form.ping_mode ?? ''} onChange={(e) => setForm({ ...form, ping_mode: e.target.value as Branding['ping_mode'] })}>
                    <option value="">{t('br.pingDefault')}</option>
                    <option value="default">default</option>
                    <option value="double">double</option>
                    <option value="keepalive">keepalive</option>
                  </Select>
                </Field>
                <Field label={t('br.pingUrl')} className="sm:col-span-2">
                  <Input value={form.ping_url ?? ''} onChange={(e) => setForm({ ...form, ping_url: e.target.value })} placeholder="https://cp.cloudflare.com/generate_204" />
                </Field>
              </div>
            </div>
          </div>
          <Button type="submit" loading={busy}>
            {t('common.save')}
          </Button>
        </form>

        <div>
          <div className="mb-2 text-xs font-medium text-muted-foreground">{t('br.preview')}</div>
          {/* Mimics how Happ renders a subscription card. */}
          <div className="overflow-hidden rounded-2xl bg-[#25235a] text-white shadow-lg ring-1 ring-black/10">
            <div className="flex items-center gap-3 px-4 py-3">
              <div className="min-w-0 flex-1">
                <div className="truncate text-lg font-semibold">{form.title || '—'}</div>
                <div className="text-[11px] text-white/50">10.10.2026 12:25 | Autoupdate - {form.update_hours} h.</div>
              </div>
              <RefreshCw className="h-4 w-4 text-white/70" />
              <Gauge className="h-4 w-4 text-white/70" />
              <MoreHorizontal className="h-4 w-4 text-white/70" />
            </div>
            <div className="flex items-center gap-2 bg-[#2d2b6b] px-4 py-2 text-[11px]">
              <Info className="h-4 w-4 shrink-0 text-white/60" />
              <div className="flex-1 rounded border border-black/60 py-0.5 text-center">846.1MB/250.0GB</div>
              <span className="whitespace-nowrap">Expires: 29.10.2026</span>
            </div>
            {preview && <div className="whitespace-pre-line break-words px-4 py-4 text-center text-sm leading-relaxed">{preview}</div>}
            {form.support_url && <div className="border-t border-white/10 px-4 py-2 text-center text-xs text-white/70">{t('sub.support')}</div>}
          </div>
          <p className="mt-2 text-xs text-faint">{t('br.previewNote')}</p>
        </div>
      </div>
    </Card>
  )
}
