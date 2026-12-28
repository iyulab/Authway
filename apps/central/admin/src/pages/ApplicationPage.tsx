import React, { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { Button, Card, ConfirmDialog, EmptyState, Loading } from '@/components/ui'
import { ApplicationClients } from '@/components/applications/ApplicationClients'
import { ApplicationFormModal } from '@/components/applications/ApplicationFormModal'
import { RoleRow } from '@/components/applications/RoleRow'
import { apiErrorMessage, applicationsApi } from '@/lib/api'
import { useTenantStore } from '@/stores/tenant'

// What an application's developer runs for it to declare its roles.
const DECLARE = `curl -X PUT "$API/api/v1/application/roles" \\
  -u "$CLIENT_ID:$CLIENT_SECRET" -H "Content-Type: application/json" \\
  -d '{"roles":[{"key":"editor","name":"Editor"}]}'`

/** One application: the roles it declared and who has them, and its clients. */
const ApplicationPage: React.FC = () => {
  const { t } = useTranslation('applications')
  const { applicationId = '' } = useParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const tenantId = useTenantStore((s) => s.selectedTenant?.id) ?? ''
  const [open, setOpen] = useState<'edit' | 'delete' | null>(null)

  const application = useQuery({
    queryKey: ['applications', tenantId, 'one', applicationId],
    queryFn: async () => {
      const [one, roles] = await Promise.all([applicationsApi.get(applicationId), applicationsApi.roles(applicationId)])
      return { ...one.data, roles: roles.data.roles }
    },
    retry: false,
  })
  const drop = useMutation({
    mutationFn: () => applicationsApi.delete(applicationId),
    onSuccess: () => {
      navigate('/applications')
      // Read again by the list; this page would ask for what is gone.
      queryClient.invalidateQueries({ queryKey: ['applications'], refetchType: 'none' })
      toast.success(t('remove.done'))
    },
    onError: (error) => toast.error(apiErrorMessage(error, 'applications:remove.failed')),
  })

  const back = (
    <Link to="/applications" className="text-sm font-medium text-indigo-600 hover:underline">
      ← {t('page.back')}
    </Link>
  )

  if (application.isLoading) return <Loading message={t('loading')} />
  if (!application.data) {
    const status = (application.error as { response?: { status?: number } } | null)?.response?.status
    return (
      <div className="space-y-6">
        {back}
        <div className="py-12 text-center">
          <p className="text-red-600">{status === 404 ? t('page.gone') : t('loadFailed')}</p>
          {status !== 404 && (
            <Button className="mt-4" onClick={() => application.refetch()}>
              {t('retry')}
            </Button>
          )}
        </div>
      </div>
    )
  }

  const { name, description, audience, roles } = application.data
  return (
    <div className="space-y-6">
      {back}
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h1 className="text-2xl font-bold text-gray-900 [overflow-wrap:anywhere]">{name}</h1>
          {description && <p className="mt-1 text-sm text-gray-700 [overflow-wrap:anywhere]">{description}</p>}
          {audience.length > 0 && (
            <p className="mt-2 text-sm text-gray-500 [overflow-wrap:anywhere]">
              {t('page.servers')} {audience.join(', ')}
            </p>
          )}
        </div>
        <div className="flex shrink-0 gap-2">
          <Button variant="secondary" onClick={() => setOpen('edit')}>
            {t('page.edit')}
          </Button>
          <Button variant="danger" onClick={() => setOpen('delete')}>
            {t('page.delete')}
          </Button>
        </div>
      </div>

      <Card>
        <h2 className="border-b border-gray-200 px-6 py-4 text-base font-semibold text-gray-900">{t('roles.title')}</h2>
        {roles.length === 0 ? (
          <div className="pb-6">
            <EmptyState title={t('roles.undeclared')} description={t('roles.undeclaredHelp')} />
            <pre className="mx-6 overflow-x-auto rounded-md bg-gray-900 p-4 text-xs text-gray-100">{DECLARE}</pre>
          </div>
        ) : (
          <div>
            {roles.map((r) => (
              <RoleRow key={r.key} applicationId={applicationId} role={r} />
            ))}
          </div>
        )}
      </Card>

      <ApplicationClients applicationId={applicationId} tenantId={tenantId} />

      {open === 'edit' && <ApplicationFormModal application={application.data} onClose={() => setOpen(null)} onSaved={() => setOpen(null)} />}
      <ConfirmDialog
        isOpen={open === 'delete'}
        onClose={() => setOpen(null)}
        onConfirm={() => drop.mutate()}
        title={t('remove.title', { name })}
        message={t('remove.message')}
        confirmText={t('remove.confirm')}
        cancelText={t('form.cancel')}
        isLoading={drop.isPending}
      />
    </div>
  )
}

export default ApplicationPage
