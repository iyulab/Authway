import React, { useId, useRef, useState } from 'react'
import { useQuery } from '@tanstack/react-query'
import { useTranslation } from 'react-i18next'
import { Input } from '@/components/ui'
import { usersApi, type User } from '@/lib/api'
import { useSettled } from '@/lib/useSettled'

const SHOWN = 8

export interface AddPersonProps {
  groupId: string
  onAdd: (person: User) => void
}

/** Finds the tenant's accounts as one types and hands over the one chosen. Those in the group already are shown so. */
export const AddPerson: React.FC<AddPersonProps> = ({ groupId, onAdd }) => {
  const { t } = useTranslation('groups')
  const listId = useId()
  const input = useRef<HTMLInputElement>(null)
  const [text, setText] = useState('')
  const [at, setAt] = useState(0)
  const searched = useSettled(text.trim())

  const { data, error } = useQuery({
    queryKey: ['groups', 'candidates', groupId, searched],
    queryFn: async () => {
      const { users, total } = (await usersApi.search({ text: searched, limit: SHOWN })).data
      const inIt = await Promise.all(users.map(async (u) => (await usersApi.groups(u.id)).data.groups.some((g) => g.id === groupId)))
      return { people: users.map((u, i) => ({ ...u, inIt: inIt[i] })), more: total - users.length }
    },
    enabled: !!searched,
    staleTime: 0,
  })

  const open = !!text.trim() && text.trim() === searched && (!!data || !!error)
  const people = (open && data?.people) || []
  const free = people.filter((p) => !p.inIt)
  const active = free[Math.min(at, free.length - 1)]

  const choose = (person: User) => {
    setText('')
    setAt(0)
    onAdd(person)
    input.current?.focus()
  }

  return (
    <div className="relative">
      <Input
        ref={input}
        type="search"
        role="combobox"
        aria-expanded={open}
        aria-controls={listId}
        aria-autocomplete="list"
        aria-activedescendant={active ? `${listId}-${active.id}` : undefined}
        aria-label={t('page.find')}
        placeholder={t('page.find')}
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
          else if (e.key === 'Enter' && active) choose(active)
          else return
          e.preventDefault()
        }}
      />
      {open && (
        <div className="absolute inset-x-0 z-10 mt-1 max-h-80 overflow-y-auto rounded-md border border-gray-200 bg-white shadow-lg">
          <ul id={listId} role="listbox" aria-label={t('page.find')}>
            {people.map((p) => (
              <li
                key={p.id}
                id={`${listId}-${p.id}`}
                role="option"
                aria-selected={p === active}
                aria-disabled={p.inIt}
                onClick={() => !p.inIt && choose(p)}
                className={`flex items-center justify-between gap-3 px-4 py-2 text-sm ${
                  p.inIt ? 'text-gray-500' : 'cursor-pointer hover:bg-indigo-50'
                } ${p === active ? 'bg-indigo-50' : ''}`}
              >
                <span className="min-w-0 [overflow-wrap:anywhere]">
                  {p.name && <span className="mr-2 font-medium">{p.name}</span>}
                  <span className="text-gray-500">{p.email}</span>
                </span>
                {p.inIt && <span className="shrink-0 text-xs">{t('page.alreadyIn')}</span>}
              </li>
            ))}
          </ul>
          <div role="status" className="px-4 text-sm text-gray-500 [&:not(:empty)]:py-2">
            {error
              ? t('page.searchFailed')
              : people.length === 0
                ? t('page.nobody')
                : data && data.more > 0
                  ? t('page.more', { count: data.more })
                  : null}
          </div>
        </div>
      )}
    </div>
  )
}
