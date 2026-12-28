import React, { useState } from 'react'
import { keepPreviousData, useQuery } from '@tanstack/react-query'
import { Link, useNavigate } from 'react-router'
import { useTranslation } from 'react-i18next'
import { IdentificationIcon } from '@heroicons/react/24/outline'
import { Button, Card, EmptyState, Input, Loading, Pagination } from '@/components/ui'
import { ApplicationFormModal } from '@/components/applications/ApplicationFormModal'
import { applicationsApi } from '@/lib/api'
import { useSettled } from '@/lib/useSettled'
import { formatNumber } from '@/lib/utils'
import { useTenantStore } from '@/stores/tenant'

const PER_PAGE = 20

/** The tenant's applications that leave to it who has which of their roles. */
const ApplicationsPage: React.FC = () => {
  const { t } = useTranslation('applications')
  const navigate = useNavigate()
  const tenantId = useTenantStore((s) => s.selectedTenant?.id)
  const [text, setText] = useState('')
  const [page, setPage] = useState(1)
  const [creating, setCreating] = useState(false)
  const searched = useSettled(text.trim())

  const { data, isLoading, error, refetch } = useQuery({
    queryKey: ['applications', tenantId, searched, page],
    queryFn: async () =>
      (await applicationsApi.list({ ...(searched ? { q: searched } : {}), limit: PER_PAGE, offset: (page - 1) * PER_PAGE })).data,
    enabled: !!tenantId,
    placeholderData: keepPreviousData,
  })

  if (isLoading) return <Loading message={t('loading')} />
  if (error || !data) {
    return (
      <div className="py-12 text-center">
        <p className="text-red-600">{t('loadFailed')}</p>
        <Button className="mt-4" onClick={() => refetch()}>
          {t('retry')}
        </Button>
      </div>
    )
  }

  const { applications, total } = data
  const noneYet = total === 0 && !searched && !text

  return (
    <div className="space-y-6">
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div>
          <h1 className="text-2xl font-bold text-gray-900">{t('title')}</h1>
          <p className="mt-2 text-sm text-gray-700">{t('subtitle')}</p>
        </div>
        {!noneYet && (
          <Button className="shrink-0" onClick={() => setCreating(true)}>
            {t('create')}
          </Button>
        )}
      </div>

      <Card>
        {noneYet ? (
          <EmptyState
            icon={<IdentificationIcon className="h-12 w-12" />}
            title={t('empty.title')}
            description={t('empty.help')}
            action={<Button onClick={() => setCreating(true)}>{t('create')}</Button>}
          />
        ) : (
          <>
            <div className="border-b border-gray-200 p-4">
              <Input
                type="search"
                aria-label={t('search')}
                placeholder={t('search')}
                value={text}
                onChange={(e) => {
                  setText(e.target.value)
                  setPage(1)
                }}
              />
            </div>
            {applications.length === 0 ? (
              <EmptyState title={t('empty.noMatch')} />
            ) : (
              <table className="min-w-full divide-y divide-gray-200">
                <thead className="bg-gray-50 text-left text-xs font-medium uppercase tracking-wider text-gray-500">
                  <tr>
                    <th className="px-6 py-3">{t('columns.name')}</th>
                    <th className="px-6 py-3 text-right">{t('columns.roles')}</th>
                    <th className="hidden px-6 py-3 text-right sm:table-cell">{t('columns.clients')}</th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-gray-200 text-sm">
                  {applications.map((a) => (
                    <tr key={a.id} className="hover:bg-gray-50">
                      <td className="px-6 py-4 [overflow-wrap:anywhere]">
                        <Link to={`/applications/${a.id}`} className="font-medium text-indigo-600 hover:text-indigo-900 hover:underline">
                          {a.name}
                        </Link>
                        {a.description && <div className="text-gray-500">{a.description}</div>}
                      </td>
                      <td className="px-6 py-4 text-right text-gray-900">{formatNumber(a.role_count)}</td>
                      <td className="hidden px-6 py-4 text-right text-gray-900 sm:table-cell">{formatNumber(a.client_count)}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            )}
            {total > PER_PAGE && (
              <Pagination
                currentPage={page}
                totalPages={Math.ceil(total / PER_PAGE)}
                totalItems={total}
                itemsPerPage={PER_PAGE}
                onPageChange={setPage}
              />
            )}
          </>
        )}
      </Card>

      {creating && <ApplicationFormModal onClose={() => setCreating(false)} onSaved={(a) => navigate(`/applications/${a.id}`)} />}
    </div>
  )
}

export default ApplicationsPage
