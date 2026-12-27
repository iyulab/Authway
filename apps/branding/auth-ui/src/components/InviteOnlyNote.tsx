import { useTranslation } from 'react-i18next'

/** Where a contact that is an address alone leads; undefined for a line of text, which is shown as it is. */
export function contactHref(contact: string): string | undefined {
  if (/^[\w.+-]+@[\w-]+(\.[\w-]+)+$/.test(contact)) return `mailto:${contact}`
  return /^https:\/\/[^\s/@]+(\/\S*)?$/i.test(contact) && URL.canParse(contact) ? contact : undefined
}

/**
 * Says that the service is for invited people, and whom to ask for an
 * invitation where the tenant names someone. Both are the tenant's, the same
 * whatever address was typed, so they tell nothing about any account.
 */
export function InviteOnlyNote({ contact, className }: { contact?: string; className?: string }) {
  const { t } = useTranslation()
  const href = contact && contactHref(contact)
  return (
    <div data-testid="invite-only-note" className={className}>
      <p>{t('auth:login.inviteOnly')}</p>
      {contact && (
        <p className="mt-1 break-words">
          {t('auth:login.inviteContact')}{' '}
          {href ? (
            <a href={href} rel="noopener noreferrer" className="font-medium text-indigo-600 hover:underline">
              {contact}
            </a>
          ) : (
            contact
          )}
        </p>
      )}
    </div>
  )
}
