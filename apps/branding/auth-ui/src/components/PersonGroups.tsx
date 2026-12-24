import React, { useCallback, useEffect, useState } from 'react'
import { useTranslation } from 'react-i18next'
import { useLoad } from '../utils/useLoad'
import { problemMessage } from '../utils/problem'
import { refusal } from '../pages/accountSession'

export interface PersonGroup {
  id: string
  name: string
}

const SHOWN = 20

/**
 * The groups of one person, on the people page: a box to tick for each group of
 * the organization. A tick is sent at once, and undone on the screen when it is
 * refused.
 */
export const PersonGroups: React.FC<{
  person: { id: string; groups?: PersonGroup[] }
  call: (path: string, init?: RequestInit) => Promise<Response>
  signIn: () => void
}> = ({ person, call, signIn }) => {
  const { t } = useTranslation(['people', 'common', 'auth'])
  const [mine, setMine] = useState(() => new Set((person.groups ?? []).map((g) => g.id)))
  // Listed first whatever the search finds: the person's groups when this
  // opened and those ticked in a search, so that a cleared box can be ticked again.
  const [kept, setKept] = useState(() => person.groups ?? [])
  const [text, setText] = useState('')
  const [query, setQuery] = useState('')
  const [found, setFound] = useState<{ groups: PersonGroup[]; total: number } | null>(null)
  const [saving, setSaving] = useState<string | null>(null)
  const [error, setError] = useState<string | null>(null)
  const [needsSignIn, setNeedsSignIn] = useState(false)

  useEffect(() => {
    const timer = setTimeout(() => setQuery(text.trim()), 250)
    return () => clearTimeout(timer)
  }, [text])

  useLoad(
    useCallback(
      async (signal: AbortSignal) => {
        const res = await call(`/api/v1/people/groups?${new URLSearchParams({ q: query, limit: String(SHOWN) })}`, { signal })
        if (!res.ok) throw new Error('groups')
        const page = (await res.json()) as { groups: PersonGroup[]; total: number }
        if (!signal.aborted) setFound(page)
      },
      [call, query],
    ),
    () => setError(t('people:groups.loadFailed')),
  )

  const toggle = async (g: PersonGroup) => {
    const into = !mine.has(g.id)
    const set = (is: boolean) =>
      setMine((now) => {
        const next = new Set(now)
        if (is) next.add(g.id)
        else next.delete(g.id)
        return next
      })
    if (query && !kept.some((k) => k.id === g.id)) setKept([...kept, g])
    setSaving(g.id)
    setError(null)
    set(into)
    try {
      const res = await call(`/api/v1/people/${person.id}/groups/${g.id}`, { method: into ? 'PUT' : 'DELETE' })
      if (!res.ok) {
        set(!into)
        const problem = await refusal(res)
        if (problem.code === 'insufficient_user_authentication') setNeedsSignIn(true)
        else setError(problemMessage(problem, t('common:errorOccurred')))
      }
    } catch {
      set(!into)
      setError(t('common:errorOccurred'))
    } finally {
      setSaving(null)
    }
  }

  const page = found?.groups ?? []
  const groups = query ? page : [...kept, ...page.filter((g) => !kept.some((k) => k.id === g.id))]
  const more = found ? found.total - page.length : 0

  return (
    <>
      <p className="text-sm text-gray-700">{t('people:groups.body')}</p>
      <input
        type="search"
        aria-label={t('people:groups.find')}
        placeholder={t('people:groups.find')}
        value={text}
        onChange={(e) => setText(e.target.value)}
        className="mt-3 w-full rounded-lg border border-gray-300 bg-white px-3 py-2.5 text-sm"
      />
      {needsSignIn && (
        <div role="alert" className="mt-2 text-sm text-gray-700">
          {t('people:signInAgain')}{' '}
          <button type="button" className="font-medium text-blue-700 underline" onClick={signIn}>
            {t('auth:account.signInAgainButton')}
          </button>
        </div>
      )}
      {error && (
        <p role="alert" className="mt-2 text-sm text-red-700">
          {error}
        </p>
      )}
      <ul aria-busy={!found} className="mt-2 max-h-72 overflow-y-auto">
        {groups.map((g) => (
          <li key={g.id}>
            <label className="flex cursor-pointer items-center gap-3 rounded-md px-2 py-2.5 text-sm hover:bg-gray-100">
              <input type="checkbox" className="size-4 shrink-0" checked={mine.has(g.id)} aria-busy={saving === g.id} disabled={saving !== null} onChange={() => void toggle(g)} />
              <span className="min-w-0 break-words">{g.name}</span>
            </label>
          </li>
        ))}
      </ul>
      {found && groups.length === 0 && <p className="py-4 text-center text-sm text-gray-500">{query ? t('people:groups.none') : t('people:groups.noneYet')}</p>}
      {more > 0 && <p className="mt-1 text-[13px] text-gray-500">{t('people:groups.more', { number: more })}</p>}
    </>
  )
}
