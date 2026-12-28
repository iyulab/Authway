import React, { useId, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Input } from '@/components/ui'
import { groupsApi, usersApi, type HeldRoles } from '@/lib/api'
import { useSettled } from '@/lib/useSettled'

const SHOWN = 6

/** A person or a group that a role can be given to. */
export interface Holder {
  kind: 'user' | 'group'
  id: string
  name: string
}

export interface FindHolderProps {
  applicationId: string
  role: string
  onChoose: (holder: Holder) => void
}

/** Finds the tenant's people and groups as one types and hands over the one chosen. Those that were given the role are shown so. */
export const FindHolder: React.FC<FindHolderProps> = ({ applicationId, role, onChoose }) => {
  const { t } = useTranslation('applications')
  const listId = useId()
  const [text, setText] = useState('')
  const [at, setAt] = useState(0)
  const searched = useSettled(text.trim())

  const { data, error } = useQuery({
    queryKey: ['applications', 'candidates', applicationId, role, searched],
    queryFn: async () => {
      const [people, groups] = await Promise.all([
        usersApi.search({ text: searched, limit: SHOWN }),
        groupsApi.list({ q: searched, limit: SHOWN }),
      ])
      const given = ({ applications }: { applications: HeldRoles[] }) =>
        !!applications.find((a) => a.id === applicationId)?.roles.some((r) => r.key === role && r.direct)
      const found = await Promise.all([
        ...groups.data.groups.map(async (g) => ({
          kind: 'group' as const, id: g.id, name: g.name, email: '', has: given((await groupsApi.roles(g.id)).data),
        })),
        ...people.data.users.map(async (u) => ({
          kind: 'user' as const, id: u.id, name: u.name || u.email, email: u.name ? u.email : '', has: given((await usersApi.roles(u.id)).data),
        })),
      ])
      return { found, more: people.data.total + groups.data.total - found.length }
    },
    enabled: !!searched,
    staleTime: 0,
  })

  const open = !!text.trim() && text.trim() === searched && (!!data || !!error)
  const found = (open && data?.found) || []
  const free = found.filter((h) => !h.has)
  const active = free[Math.min(at, free.length - 1)]

  return (
    <div className="relative">
      <Input
        type="search"
        role="combobox"
        autoFocus
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={active ? `${listId}-${active.id}` : undefined}
        aria-label={t('roles.find')}
        placeholder={t('roles.find')}
        autoComplete="off"
        value={text}
        onChange={(e) => {
          setText(e.target.value)
          setAt(0)
        }}
        onKeyDown={(e) => {
          if (e.key === 'Escape') setText('')
          if (!open || !free.length) return
          if (e.key === 'ArrowDown') setAt((i) => (i + 1) % free.length)
          else if (e.key === 'ArrowUp') setAt((i) => (i - 1 + free.length) % free.length)
          else if (e.key === 'Enter' && active) onChoose(active)
          else return
          e.preventDefault()
        }}
      />
      {open && (
        <div className="absolute inset-x-0 z-10 mt-1 max-h-80 overflow-y-auto rounded-md border border-gray-200 bg-white shadow-lg">
          <ul id={listId} role="listbox" aria-label={t('roles.find')}>
            {found.map((h) => (
              <li
                key={h.id}
                id={`${listId}-${h.id}`}
                role="option"
                aria-selected={h === active}
                aria-disabled={h.has}
                onClick={() => !h.has && onChoose(h)}
                className={`flex items-center justify-between gap-3 px-4 py-2 text-sm ${
                  h.has ? 'text-gray-500' : 'cursor-pointer hover:bg-indigo-50'
                } ${h === active ? 'bg-indigo-50' : ''}`}
              >
                <HolderName {...h} />
                {h.has && <span className="shrink-0 text-xs">{t('roles.has')}</span>}
              </li>
            ))}
          </ul>
          <div role="status" className="px-4 text-sm text-gray-500 [&:not(:empty)]:py-2">
            {error
              ? t('roles.searchFailed')
              : found.length === 0
                ? t('roles.noMatch')
                : data && data.more > 0
                  ? t('roles.more', { count: data.more })
                  : null}
          </div>
        </div>
      )}
    </div>
  )
}

/** Who a role is given to, a group marked as one. */
export const HolderName: React.FC<{ kind: 'user' | 'group'; name: string; email?: string; suspended?: boolean }> = ({ kind, name, email, suspended }) => {
  const { t } = useTranslation('applications')
  return (
    <span className="min-w-0 [overflow-wrap:anywhere]">
      {kind === 'group' && <span className="mr-2 rounded bg-indigo-50 px-1.5 py-0.5 text-xs text-indigo-700">{t('roles.group')}</span>}
      <span className="mr-2 font-medium">{name}</span>
      {email && <span className="text-gray-500">{email}</span>}
      {suspended && <span className="text-gray-500"> · {t('roles.suspended')}</span>}
    </span>
  )
}
