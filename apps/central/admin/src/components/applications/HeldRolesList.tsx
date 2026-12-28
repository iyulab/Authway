import React from 'react'
import { useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { useTranslation } from 'react-i18next'
import { groupsApi, usersApi } from '@/lib/api'

/** The roles a person or a group has, by application, with the group each came by. Nothing where they have none. */
export const HeldRolesList: React.FC<{ of: 'user' | 'group'; id: string; heading: React.ReactNode }> = ({ of, id, heading }) => {
  const { t } = useTranslation('applications')
  const { data, error } = useQuery({
    queryKey: ['applications', 'held', of, id],
    queryFn: async () => (await (of === 'user' ? usersApi : groupsApi).roles(id)).data.applications,
  })
  if (error) return <p className="text-sm text-red-600">{t('held.loadFailed')}</p>
  if (!data?.length) return null
  return (
    <div>
      {heading}
      <ul className="mt-1 space-y-1 text-sm">
        {data.map((a) => (
          <li key={a.id} className="[overflow-wrap:anywhere]">
            <Link to={`/applications/${a.id}`} className="font-medium text-indigo-600 hover:underline">
              {a.name}
            </Link>
            {': '}
            {a.roles
              .map((r) => (r.direct || of === 'group' ? r.name : t('held.by', { role: r.name, groups: r.groups.map((g) => g.name).join(', ') })))
              .join(', ')}
          </li>
        ))}
      </ul>
    </div>
  )
}
