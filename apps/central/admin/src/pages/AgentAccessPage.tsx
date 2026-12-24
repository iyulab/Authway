import React, { useState } from 'react'
import { useMutation, useQuery } from '@tanstack/react-query'
import { Link } from 'react-router'
import { useTranslation } from 'react-i18next'
import LanguageSwitcher from '@/components/LanguageSwitcher'
import { Button, Checkbox, Input, Select } from '@/components/ui'
import { agentAccessApi, apiErrorMessage, consoleApi, tenantsApi } from '@/lib/api'
import { permissionKey } from '@/lib/agentAccess'

/**
 * Where a person decides once what an agent may do in one of their tenants,
 * and until when (dev-docs/agent-access.md). What the agent calls itself is
 * its own word; the code is what ties the page to the agent in front of them.
 */
const AgentAccessPage: React.FC<{ requestId: string }> = ({ requestId }) => {
  const { t } = useTranslation('agents')
  const [tenantId, setTenantId] = useState('')
  const [dropped, setDropped] = useState<string[]>([])
  const [days, setDays] = useState<string | null>(null)

  const { data: request, isLoading, error } = useQuery({
    queryKey: ['agent-access', requestId],
    queryFn: () => agentAccessApi.get(requestId).then((res) => res.data),
    retry: false,
  })
  const { data: me } = useQuery({ queryKey: ['console-me'], queryFn: () => consoleApi.me().then((res) => res.data) })
  const { data: tenants = [] } = useQuery({
    queryKey: ['tenants'],
    queryFn: () => tenantsApi.list().then((res) => (Array.isArray(res.data) ? res.data : [])),
  })

  const decide = useMutation({
    mutationFn: (approve: boolean) =>
      (approve
        ? agentAccessApi.approve(requestId, {
            tenant_id: tenantId,
            permissions: (request?.permissions ?? []).filter((p) => !dropped.includes(p)),
            days: Number(days ?? request?.days),
          })
        : agentAccessApi.refuse(requestId)
      ).then((res) => res.data),
  })

  const owned = tenants.filter(
    (tenant) => tenant.active && (me?.operator || me?.memberships?.some((m) => m.tenant_id === tenant.id && m.role === 'owner')),
  )
  const status = decide.data?.status ?? request?.status
  const asked = request?.permissions ?? []
  const nothingLeft = asked.every((p) => dropped.includes(p))
  const wanted = Number(days ?? request?.days ?? 0)
  const daysWrong = request !== undefined && !(Number.isInteger(wanted) && wanted >= 1 && wanted <= request.days)

  return (
    <div className="relative min-h-screen flex items-center justify-center bg-gray-50 px-4 py-12">
      <LanguageSwitcher className="absolute right-4 top-4" />
      <main className="w-full max-w-lg bg-white rounded-xl border border-gray-200 p-6 space-y-6">
        <h1 className="text-xl font-semibold text-gray-900">{t('title')}</h1>
        {isLoading ? null : !request ? (
          <p role="alert" className="text-sm text-gray-700">
            {apiErrorMessage(error, 'agents:gone')}
          </p>
        ) : status !== 'waiting' ? (
          <div className="space-y-4">
            <p role="status" className="text-sm text-gray-700">
              {t(`done.${status}`)}
            </p>
            <Link to="/" className="text-sm text-indigo-600 hover:text-indigo-500">
              {t('toConsole')}
            </Link>
          </div>
        ) : (
          <form
            className="space-y-6"
            onSubmit={(event) => {
              event.preventDefault()
              decide.mutate(true)
            }}
          >
            <div className="space-y-2">
              <p className="text-sm text-gray-700">{t('asks', { name: request.name })}</p>
              <p className="text-sm text-gray-700">{t('compare')}</p>
              <p className="font-mono text-2xl tracking-widest text-gray-900 bg-gray-50 rounded-md py-3 text-center" data-testid="user-code">
                {request.user_code}
              </p>
            </div>

            <Select
              label={t('tenant')}
              value={tenantId}
              onChange={(event) => setTenantId(event.target.value)}
              options={[{ value: '', label: t('pick') }, ...owned.map((tenant) => ({ value: tenant.id, label: tenant.name }))]}
              helperText={t('tenantHelp')}
            />

            <fieldset className="space-y-3">
              <legend className="text-sm font-medium text-gray-700">{t('may')}</legend>
              {asked.map((permission) => (
                <Checkbox
                  key={permission}
                  label={t(permissionKey(permission, 'name'))}
                  description={t(permissionKey(permission, 'says'))}
                  checked={!dropped.includes(permission)}
                  onChange={(event) =>
                    setDropped((was) => (event.target.checked ? was.filter((p) => p !== permission) : [...was, permission]))
                  }
                />
              ))}
            </fieldset>

            <Input
              label={t('days')}
              type="number"
              min={1}
              max={request.days}
              value={days ?? String(request.days)}
              onChange={(event) => setDays(event.target.value)}
              helperText={t('daysHelp', { count: request.days })}
            />

            <p className="text-sm text-gray-500">{t('never')}</p>
            {decide.error && (
              <p role="alert" className="text-sm text-red-700">
                {apiErrorMessage(decide.error, 'agents:failed')}
              </p>
            )}
            <div className="flex justify-end gap-3">
              <Button type="button" variant="secondary" disabled={decide.isPending} onClick={() => decide.mutate(false)}>
                {t('refuse')}
              </Button>
              <Button type="submit" isLoading={decide.isPending} disabled={!tenantId || nothingLeft || daysWrong}>
                {t('approve')}
              </Button>
            </div>
          </form>
        )}
      </main>
    </div>
  )
}

export default AgentAccessPage
