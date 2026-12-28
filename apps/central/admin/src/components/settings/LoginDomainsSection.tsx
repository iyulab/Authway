import React, { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { GlobeAltIcon } from '@heroicons/react/24/outline'
import { apiErrorMessage, loginDomainsApi, refusalAt, type LoginDomain } from '@/lib/api'
import { Button, ConfirmDialog, Input } from '@/components/ui'

// Whether something is still to happen before the host shows the screen.
const settling = ({ hosting }: LoginDomain) => hosting?.status === 'pending' || hosting?.status === 'failed'

/**
 * The hosts the tenant shows its login screen at (dev-docs/login-domains.md):
 * a host is registered, proved with the TXT record it is given, and then named
 * by a client as its login domain. Until it is proved the client's screens
 * stay at the deployment's own address.
 */
const LoginDomainsSection: React.FC<{ tenantId: string }> = ({ tenantId }) => {
  const { t } = useTranslation('settings')
  const queryClient = useQueryClient()
  const [host, setHost] = useState('')
  const [removing, setRemoving] = useState<string | null>(null)

  const key = ['login-domains', tenantId]
  const { data: domains, isLoading } = useQuery({
    queryKey: key,
    queryFn: async () => (await loginDomainsApi.list(tenantId)).data.login_domains,
    // A host becomes ready by itself once its CNAME is there.
    refetchInterval: ({ state }) =>
      state.data?.some((domain) => settling(domain)) ? 30_000 : false,
  })
  const refresh = () => queryClient.invalidateQueries({ queryKey: key })

  const add = useMutation({
    mutationFn: (name: string) => loginDomainsApi.add(tenantId, name),
    onSuccess: () => {
      setHost('')
      refresh()
    },
  })
  const verify = useMutation({
    mutationFn: (name: string) => loginDomainsApi.verify(tenantId, name),
    onSuccess: (_, name) => {
      toast.success(t('loginDomains.toast.proved', { host: name }))
      refresh()
    },
    onError: (error: unknown) => {
      toast.error(apiErrorMessage(error, 'settings:loginDomains.toast.verifyFailed', 'settings:loginDomains.refusals'))
      // A host proved before is no longer when its record is gone.
      refresh()
    },
  })
  const remove = useMutation({
    mutationFn: (name: string) => loginDomainsApi.remove(tenantId, name),
    onSuccess: () => {
      setRemoving(null)
      refresh()
      queryClient.invalidateQueries({ queryKey: ['clients'] })
    },
    onError: (error: unknown) => toast.error(apiErrorMessage(error, 'settings:loginDomains.toast.removeFailed')),
  })

  const submit = (event: React.FormEvent) => {
    event.preventDefault()
    const name = host.trim().toLowerCase()
    if (name) add.mutate(name)
  }

  return (
    <section className="bg-white shadow-sm rounded-lg" aria-labelledby="login-domains-title">
      <div className="px-4 py-5 sm:px-6 border-b border-gray-200 flex items-center">
        <GlobeAltIcon className="h-6 w-6 text-gray-400 mr-3" />
        <div>
          <h3 id="login-domains-title" className="text-lg leading-6 font-medium text-gray-900">
            {t('loginDomains.title')}
          </h3>
          <p className="mt-1 max-w-2xl text-sm text-gray-500">{t('loginDomains.description')}</p>
        </div>
      </div>

      <div className="px-4 py-5 sm:px-6 space-y-4">
        <form onSubmit={submit} className="flex items-start gap-2">
          <div className="flex-1">
            <Input
              id="login-domain-host"
              label={t('loginDomains.host')}
              placeholder="login.example.com"
              value={host}
              onChange={(e) => setHost(e.target.value)}
              error={add.error ? (refusalAt(add.error, 'host') ?? apiErrorMessage(add.error, 'settings:loginDomains.toast.addFailed', 'settings:loginDomains.refusals')) : undefined}
              helperText={t('loginDomains.hostHelp')}
            />
          </div>
          <Button type="submit" className="mt-6" isLoading={add.isPending} disabled={!host.trim()}>
            {t('loginDomains.add')}
          </Button>
        </form>

        {isLoading ? null : !domains?.length ? (
          <p className="text-sm text-gray-500">{t('loginDomains.none')}</p>
        ) : (
          <ul className="divide-y divide-gray-200 border border-gray-200 rounded-md">
            {domains.map((domain) => (
              <DomainRow
                key={domain.host}
                domain={domain}
                verifying={verify.isPending && verify.variables === domain.host}
                onVerify={() => verify.mutate(domain.host)}
                onRemove={() => setRemoving(domain.host)}
              />
            ))}
          </ul>
        )}

        <p className="text-sm text-gray-500">{t('loginDomains.serving')}</p>
      </div>

      <ConfirmDialog
        isOpen={removing !== null}
        onClose={() => setRemoving(null)}
        onConfirm={() => removing && remove.mutate(removing)}
        title={t('loginDomains.removeTitle')}
        message={t('loginDomains.removeMessage', { host: removing ?? '' })}
        confirmText={t('loginDomains.remove')}
        variant="danger"
        isLoading={remove.isPending}
      />
    </section>
  )
}

const DomainRow: React.FC<{ domain: LoginDomain; verifying: boolean; onVerify: () => void; onRemove: () => void }> = ({
  domain,
  verifying,
  onVerify,
  onRemove,
}) => {
  const { t } = useTranslation('settings')
  return (
    <li className="px-4 py-3 space-y-2">
      <div className="flex items-center justify-between gap-2">
        <div className="flex items-center gap-2">
          <span className="font-mono text-sm text-gray-900">{domain.host}</span>
          <span
            className={`inline-flex items-center px-2 py-0.5 rounded-full text-xs font-medium ${
              domain.proved ? 'bg-green-100 text-green-800' : 'bg-yellow-100 text-yellow-800'
            }`}
          >
            {domain.proved ? t('loginDomains.proved') : t('loginDomains.waiting')}
          </span>
        </div>
        <div className="flex gap-2">
          <Button size="sm" variant="secondary" onClick={onVerify} isLoading={verifying}>
            {domain.proved ? t('loginDomains.checkAgain') : t('loginDomains.verify')}
          </Button>
          <Button size="sm" variant="danger" onClick={onRemove}>
            {t('loginDomains.remove')}
          </Button>
        </div>
      </div>
      {!domain.proved && (
        <div className="text-sm text-gray-600">
          <p>{t('loginDomains.publish')}</p>
          <dl className="mt-1 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 font-mono text-xs bg-gray-50 rounded p-2">
            <dt className="text-gray-500">{t('loginDomains.recordName')}</dt>
            <dd className="break-all select-all">{domain.record_name}</dd>
            <dt className="text-gray-500">{t('loginDomains.recordType')}</dt>
            <dd>{domain.record_type}</dd>
            <dt className="text-gray-500">{t('loginDomains.recordValue')}</dt>
            <dd className="break-all select-all">{domain.record_value}</dd>
          </dl>
        </div>
      )}
      {domain.hosting && (
        <div className="text-sm text-gray-600">
          <p>{t(`loginDomains.hosting.${domain.hosting.status}`, { target: domain.hosting.target })}</p>
          {settling(domain) && (
            <>
              <dl className="mt-1 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 font-mono text-xs bg-gray-50 rounded p-2">
                <dt className="text-gray-500">{t('loginDomains.recordName')}</dt>
                <dd className="break-all select-all">{domain.host}</dd>
                <dt className="text-gray-500">{t('loginDomains.recordType')}</dt>
                <dd>CNAME</dd>
                <dt className="text-gray-500">{t('loginDomains.recordValue')}</dt>
                <dd className="break-all select-all">{domain.hosting.target}</dd>
              </dl>
              {domain.hosting.message && (
                <p className="mt-1 text-xs text-gray-500">
                  {t('loginDomains.hosting.reason', { reason: domain.hosting.message })}
                </p>
              )}
            </>
          )}
        </div>
      )}
    </li>
  )
}

export default LoginDomainsSection
