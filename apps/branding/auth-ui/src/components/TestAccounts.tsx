import { useTranslation } from 'react-i18next'

export interface TestAccountChoice {
  key: string
  name: string
  email: string
  note?: string
}

/**
 * The test accounts of a development installation: one press signs in as one.
 * Each button is named after its account and carries its key, so a program
 * driving the page finds it either way.
 */
export function TestAccounts({ accounts, disabled, onChoose }: {
  accounts: TestAccountChoice[]
  disabled: boolean
  onChoose: (key: string) => void
}) {
  const { t } = useTranslation('auth')
  return (
    <section aria-labelledby="test-accounts-title" data-testid="test-accounts" className="rounded-lg border border-amber-300 bg-amber-50 p-4">
      <h3 id="test-accounts-title" className="text-sm font-semibold text-amber-900">{t('login.testAccounts.title')}</h3>
      <p className="mt-1 text-xs text-amber-800">{t('login.testAccounts.message')}</p>
      <ul className="mt-3 max-h-80 space-y-2 overflow-y-auto">
        {accounts.map((a) => (
          <li key={a.key}>
            <button
              type="button"
              data-test-account={a.key}
              disabled={disabled}
              onClick={() => onChoose(a.key)}
              aria-label={t('login.testAccounts.signInAs', { name: a.name, key: a.key })}
              className="w-full rounded-md border border-amber-200 bg-white px-3 py-2 text-left hover:bg-amber-100 focus:outline-hidden focus:ring-2 focus:ring-indigo-500 disabled:cursor-not-allowed disabled:opacity-50"
            >
              <span className="flex items-baseline justify-between gap-3">
                <span className="min-w-0 break-words text-sm font-medium text-gray-900">{a.name}</span>
                <code className="shrink-0 text-xs text-gray-600">{a.key}</code>
              </span>
              <span className="block break-all text-xs text-gray-600">{a.email}</span>
              {a.note && <span className="mt-1 block break-words text-xs text-gray-700">{a.note}</span>}
            </button>
          </li>
        ))}
      </ul>
    </section>
  )
}
