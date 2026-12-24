import React, { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { CommandLineIcon } from '@heroicons/react/24/outline'
import { agentAccessApi, apiErrorMessage } from '@/lib/api'
import { permissionKey } from '@/lib/agentAccess'
import { intlLocale } from '@/i18n'
import { Button, ConfirmDialog } from '@/components/ui'

/** The agents that have access to the tenant, until when, and who approved it. An owner ends one here. */
const AgentCredentialsSection: React.FC<{ tenantId: string }> = ({ tenantId }) => {
  const { t } = useTranslation('agents')
  const queryClient = useQueryClient()
  const [ending, setEnding] = useState<{ id: string; name: string } | null>(null)
  const key = ['agent-credentials', tenantId]

  const { data: agents, error } = useQuery({
    queryKey: key,
    queryFn: () =>
      agentAccessApi
        .credentials(tenantId)
        .then((res) => res.data.service_clients.filter((c) => c.kind === 'agent' && !c.revoked_at)),
    retry: false,
  })
  const revoke = useMutation({
    mutationFn: (id: string) => agentAccessApi.revoke(tenantId, id),
    onSuccess: () => {
      setEnding(null)
      queryClient.invalidateQueries({ queryKey: key })
    },
    onError: (failure: unknown) => toast.error(apiErrorMessage(failure, 'agents:failed')),
  })

  // Someone who signed in with no account of their own is told by how they did.
  const approver = (by = '') => (by === 'admin_session' || by === 'api_key' ? t(`by.${by}`) : by)

  // Only an owner sees the tenant's credentials.
  if (error || !agents) return null

  const date = new Intl.DateTimeFormat(intlLocale(), { dateStyle: 'medium' })
  return (
    <section className="bg-white shadow-sm rounded-lg" aria-labelledby="agents-title">
      <div className="px-4 py-5 sm:px-6 border-b border-gray-200 flex items-center">
        <CommandLineIcon className="h-6 w-6 text-gray-400 mr-3" />
        <div>
          <h3 id="agents-title" className="text-lg leading-6 font-medium text-gray-900">
            {t('list.title')}
          </h3>
          <p className="mt-1 max-w-2xl text-sm text-gray-500">{t('list.help')}</p>
        </div>
      </div>
      <div className="px-4 py-5 sm:px-6">
        {agents.length === 0 ? (
          <p className="text-sm text-gray-500">{t('list.none')}</p>
        ) : (
          <ul className="divide-y divide-gray-200 border border-gray-200 rounded-md">
            {agents.map((agent) => {
              const ended = agent.expires_at ? new Date(agent.expires_at) < new Date() : false
              return (
                <li key={agent.id} className="px-4 py-3 flex items-center justify-between gap-4">
                  <div className="min-w-0">
                    <p className="text-sm font-medium text-gray-900 truncate">{agent.name}</p>
                    <p className="text-sm text-gray-500">
                      {agent.granted_scopes
                        .map((p) => t(permissionKey(p, 'name')))
                        .join(' · ')}
                    </p>
                    <p className="text-xs text-gray-500">
                      {t(ended ? 'list.ended' : 'list.until', {
                        date: agent.expires_at ? date.format(new Date(agent.expires_at)) : '',
                        by: approver(agent.approved_by),
                      })}
                    </p>
                  </div>
                  <Button size="sm" variant="danger" onClick={() => setEnding({ id: agent.id, name: agent.name })}>
                    {t('list.end')}
                  </Button>
                </li>
              )
            })}
          </ul>
        )}
      </div>
      <ConfirmDialog
        isOpen={ending !== null}
        onClose={() => setEnding(null)}
        onConfirm={() => ending && revoke.mutate(ending.id)}
        title={t('list.endTitle')}
        message={t('list.endMessage', { name: ending?.name ?? '' })}
        confirmText={t('list.end')}
        variant="danger"
        isLoading={revoke.isPending}
      />
    </section>
  )
}

export default AgentCredentialsSection
