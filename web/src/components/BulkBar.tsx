import type { ReactNode } from 'react'
import { AnimatePresence, motion } from 'framer-motion'
import { X } from './icons'
import { useI18n } from '../lib/i18n'
import { IconButton } from './ui'

// BulkBar slides in above a list while some of its items are selected and
// holds the actions that apply to all of them at once.
export function BulkBar({ count, onClear, children }: { count: number; onClear: () => void; children: ReactNode }) {
  const { t } = useI18n()
  return (
    <AnimatePresence initial={false}>
      {count > 0 && (
        <motion.div
          initial={{ height: 0, opacity: 0 }}
          animate={{ height: 'auto', opacity: 1 }}
          exit={{ height: 0, opacity: 0 }}
          transition={{ duration: 0.25, ease: [0.22, 1, 0.36, 1] }}
          className="overflow-hidden"
        >
          <div className="mb-3 flex flex-wrap items-center gap-2 rounded-card border border-border bg-muted/60 px-3 py-2.5">
            <span className="mr-1 text-sm font-medium text-foreground">{t('users.selected', { n: count })}</span>
            {children}
            <IconButton onClick={onClear} aria-label={t('bulk.clear')} title={t('bulk.clear')} className="ml-auto">
              <X className="h-4 w-4" />
            </IconButton>
          </div>
        </motion.div>
      )}
    </AnimatePresence>
  )
}

// SelectBox is the checkbox that picks one item, or all of them, for BulkBar.
export function SelectBox({ checked, onChange, label, indeterminate }: { checked: boolean; onChange: () => void; label: string; indeterminate?: boolean }) {
  return (
    <input
      type="checkbox"
      className="h-4 w-4 shrink-0 cursor-pointer rounded accent-primary"
      checked={checked}
      ref={(el) => {
        if (el) el.indeterminate = !!indeterminate && !checked
      }}
      onClick={(e) => e.stopPropagation()}
      onChange={onChange}
      aria-label={label}
      title={label}
    />
  )
}
