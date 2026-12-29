import { useEffect, useState } from 'react'
import { useI18n } from '../lib/i18n'
import { LangMenu } from '../components/LangMenu'
import { Logo } from '../components/Layout'
import { Card, CopyButton } from '../components/ui'
import { AuroraBackground } from './Login'

// AppLink is what a browser shows for an activation link. The code is in the
// part after "#", which never reaches the server.
export default function AppLink() {
  const { t } = useI18n()
  const [link, setLink] = useState(location.href)
  useEffect(() => {
    const on = () => setLink(location.href)
    window.addEventListener('hashchange', on)
    return () => window.removeEventListener('hashchange', on)
  }, [])
  const code = link.split('#')[1] ?? ''
  return (
    <div className="relative min-h-screen overflow-hidden px-4 py-8">
      <AuroraBackground />
      <div className="relative mx-auto max-w-md">
        <div className="mb-6 flex items-center justify-between">
          <Logo />
          <LangMenu />
        </div>
        <Card className="flex flex-col items-center gap-4 p-6 text-center">
          <h1 className="text-xl font-semibold text-foreground">Cloudrix VPN</h1>
          {code ? (
            <>
              <code className="rounded-lg bg-muted/60 px-4 py-3 text-lg text-foreground">{code}</code>
              <ol className="list-inside list-decimal space-y-1 text-left text-sm text-muted-foreground">
                <li>{t('appLink.step1')}</li>
                <li>{t('appLink.step2')}</li>
                <li>{t('appLink.step3')}</li>
              </ol>
              <CopyButton text={link} label={t('sub.copyLink')} />
              <p className="text-xs text-faint">{t('appLink.once')}</p>
            </>
          ) : (
            <p className="text-sm text-muted-foreground">{t('appLink.none')}</p>
          )}
        </Card>
      </div>
    </div>
  )
}
