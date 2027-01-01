import React, { useEffect, useRef } from 'react'
import { Link } from 'react-router'
import { useTranslation } from 'react-i18next'
import { httpsUrl, type AccountEntry } from '../pages/accountSession'

/** What the two pages a company looks after itself on share: people and, in an installation, its settings. */

export const BUTTON = 'rounded-lg border border-gray-300 bg-white px-4 py-2.5 text-sm font-medium disabled:opacity-50 disabled:cursor-not-allowed'
export const PRIMARY = 'rounded-lg bg-indigo-600 px-4 py-2.5 text-sm font-medium text-white hover:bg-indigo-700 disabled:opacity-50 disabled:cursor-not-allowed'
export const DANGER = 'rounded-lg bg-red-700 px-4 py-2.5 text-sm font-medium text-white hover:bg-red-800 disabled:opacity-50 disabled:cursor-not-allowed'
export const FIELD = 'rounded-lg border border-gray-300 bg-white px-3 py-2.5 text-sm'

const PAGES = { people: '/people', settings: '/settings' } as const

/** The page around what it shows: the organization's name, the way back and, for an administrator, the way between the pages. */
export const OrganizationPage: React.FC<
  React.PropsWithChildren<{
    title: string
    /** The organization's name, once it is known. */
    name?: string
    app?: AccountEntry['app']
    /** The pages to go between, with the one that is open; none for someone who has one page. */
    tabs?: { clientId: string; open: keyof typeof PAGES | null; pages: (keyof typeof PAGES)[] }
    status: string
  }>
> = ({ title, name, app, tabs, status, children }) => {
  const { t } = useTranslation(['people', 'settings', 'auth'])
  const backHref = httpsUrl(app?.client_uri)
  return (
    <div className="min-h-screen bg-gray-50">
      <main className="mx-auto max-w-[860px] px-4 pt-16 pb-20 text-gray-900 sm:pt-12">
        <div className="flex items-start justify-between gap-3">
          <div>
            <p className="min-h-6 text-gray-500">{name}</p>
            <h1 className="text-2xl font-bold">{title}</h1>
          </div>
          {backHref && (
            <a href={backHref} className="text-sm font-medium text-indigo-600 underline hover:text-indigo-500 sm:mr-24">
              {t('auth:account.backTo', { app: app!.name })}
            </a>
          )}
        </div>
        {tabs && (
          <nav aria-label={t('settings:pages')} className="mt-4 mb-5 flex gap-1 border-b border-gray-200">
            {tabs.pages.map((page) => (
              <Link
                key={page}
                to={`${PAGES[page]}?client_id=${encodeURIComponent(tabs.clientId)}`}
                aria-current={tabs.open === page ? 'page' : undefined}
                className={`-mb-px border-b-2 px-3.5 py-2.5 text-sm ${tabs.open === page ? 'border-indigo-600 font-semibold text-gray-900' : 'border-transparent text-gray-500 hover:text-gray-900'}`}
              >
                {page === 'people' ? t('people:title') : t('settings:title')}
              </Link>
            ))}
          </nav>
        )}
        {children}
      </main>
      <div role="status" className={status ? 'fixed bottom-6 left-1/2 max-w-[calc(100%-2rem)] -translate-x-1/2 rounded-lg bg-gray-900 px-4 py-3 text-sm text-white' : 'sr-only'}>
        {status}
      </div>
    </div>
  )
}

export const Mark: React.FC<React.PropsWithChildren> = ({ children }) => (
  <span className="ml-1.5 rounded-md bg-indigo-100 px-1.5 py-px text-xs font-semibold text-indigo-800">{children}</span>
)

/** A question over the page: the browser keeps the focus in it, and Escape closes it. */
export const Dialog: React.FC<React.PropsWithChildren<{ title: string; onClose: () => void }>> = ({ title, onClose, children }) => {
  const box = useRef<HTMLDialogElement>(null)
  useEffect(() => {
    const dialog = box.current!
    if (!dialog.open) dialog.showModal()
    return () => dialog.close()
  }, [])
  return (
    <dialog
      ref={box}
      aria-labelledby="question"
      onCancel={(e) => {
        e.preventDefault()
        onClose()
      }}
      className="m-auto w-[calc(100%-2rem)] max-w-[420px] rounded-2xl p-6 backdrop:bg-black/40"
    >
      <h2 id="question" className="mb-2 text-lg font-bold">
        {title}
      </h2>
      {children}
    </dialog>
  )
}
