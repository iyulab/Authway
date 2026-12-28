import React, { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { Button, Card, Select } from '@/components/ui'
import { apiErrorMessage, applicationsApi, clientsApi } from '@/lib/api'

const PAGE = 100

/** Every client of the tenant, to choose one from. */
async function allClients(tenant_id: string) {
  const first = (await clientsApi.list({ tenant_id, limit: PAGE })).data
  const rest = await Promise.all(
    Array.from({ length: Math.max(0, Math.ceil(first.total / PAGE) - 1) }, (_, i) => clientsApi.list({ tenant_id, limit: PAGE, offset: (i + 1) * PAGE })),
  )
  return [first, ...rest.map((r) => r.data)].flatMap((p) => p.clients)
}

/** The clients that are ways into an application: linking one and taking it off. */
export const ApplicationClients: React.FC<{ applicationId: string; tenantId: string }> = ({ applicationId, tenantId }) => {
  const { t } = useTranslation('applications')
  const queryClient = useQueryClient()
  const [chosen, setChosen] = useState('')
  const linked = useQuery({
    queryKey: ['applications', 'clients', applicationId],
    queryFn: async () => (await applicationsApi.clients(applicationId)).data.clients,
  })
  const all = useQuery({ queryKey: ['clients', 'all', tenantId], queryFn: () => allClients(tenantId) })
  const changed = () => queryClient.invalidateQueries({ queryKey: ['applications'] })

  const link = useMutation({
    mutationFn: (id: string) => applicationsApi.link(applicationId, id),
    onSuccess: () => {
      setChosen('')
      changed()
      toast.success(t('clients.linked'))
    },
    onError: (error) => toast.error(apiErrorMessage(error, 'applications:clients.linkFailed')),
  })
  const unlink = useMutation({
    mutationFn: (id: string) => applicationsApi.unlink(applicationId, id),
    onSuccess: () => {
      changed()
      toast.success(t('clients.unlinked'))
    },
    onError: (error) => toast.error(apiErrorMessage(error, 'applications:clients.unlinkFailed')),
  })

  const free = (all.data ?? []).filter((c) => !linked.data?.some((l) => l.id === c.id))
  return (
    <Card>
      <h2 className="border-b border-gray-200 px-6 py-4 text-base font-semibold text-gray-900">{t('clients.title')}</h2>
      <div className="space-y-3 px-6 py-4 text-sm">
        <p className="text-gray-500">{t('clients.help')}</p>
        {linked.error || all.error ? (
          <p className="text-red-600">
            {t('clients.loadFailed')}{' '}
            <button
              type="button"
              className="font-medium text-indigo-600 hover:underline"
              onClick={() => {
                linked.refetch()
                all.refetch()
              }}
            >
              {t('retry')}
            </button>
          </p>
        ) : (
          <>
            <ul className="divide-y divide-gray-100">
              {linked.data?.map((c) => (
                <li key={c.id} className="flex items-center justify-between gap-3 py-2">
                  <span className="min-w-0 [overflow-wrap:anywhere]">
                    <span className="mr-2 font-medium">{c.name}</span>
                    <span className="text-gray-500">{c.client_id}</span>
                  </span>
                  <button
                    type="button"
                    className="shrink-0 font-medium text-red-700 hover:underline disabled:opacity-50"
                    aria-label={t('clients.unlinkLabel', { name: c.name })}
                    disabled={unlink.isPending}
                    onClick={() => unlink.mutate(c.id)}
                  >
                    {t('clients.unlink')}
                  </button>
                </li>
              ))}
            </ul>
            <form
              className="flex max-w-xl gap-2"
              onSubmit={(e) => {
                e.preventDefault()
                if (chosen) link.mutate(chosen)
              }}
            >
              <Select
                aria-label={t('clients.choose')}
                placeholder={t('clients.choose')}
                value={chosen}
                onChange={(e) => setChosen(e.target.value)}
                options={free.map((c) => ({ value: c.id, label: c.name }))}
              />
              <Button type="submit" variant="secondary" className="shrink-0" disabled={!chosen} isLoading={link.isPending}>
                {t('clients.link')}
              </Button>
            </form>
          </>
        )}
      </div>
    </Card>
  )
}
