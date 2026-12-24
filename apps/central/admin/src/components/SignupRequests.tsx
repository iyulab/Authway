import React, { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { apiErrorMessage } from '@/lib/api'
import { signupRequestsApi } from '@/lib/features-api'
import { formatDay } from '@/lib/utils'
import { Button, Card, ConfirmDialog, Pagination } from '@/components/ui'

const PAGE = 10

/**
 * Who asked for an account in a tenant that approves each one, above the
 * invitations: approving sends one. Nothing is shown while nobody waits.
 */
const SignupRequests: React.FC<{ tenantId: string }> = ({ tenantId }) => {
  const { t } = useTranslation('invitations')
  const queryClient = useQueryClient()
  const [page, setPage] = useState(1)
  const [refusing, setRefusing] = useState<{ id: string; email: string } | null>(null)
  const { data, error } = useQuery({
    queryKey: ['signup-requests', tenantId, page],
    queryFn: () => signupRequestsApi.list({ tenant_id: tenantId, limit: PAGE, offset: (page - 1) * PAGE }),
  })
  const requests = data?.data.signup_requests ?? []
  const total = data?.data.total ?? 0

  // Answered or refused, the lists are read again: somebody else may have answered first.
  const answered = () => {
    setRefusing(null)
    setPage(1)
    queryClient.invalidateQueries({ queryKey: ['signup-requests'] })
    queryClient.invalidateQueries({ queryKey: ['invitations'] })
  }
  const approve = useMutation({
    mutationFn: (id: string) => signupRequestsApi.approve(id),
    onSuccess: () => toast.success(t('requests.approved')),
    onError: (e: unknown) => toast.error(apiErrorMessage(e, 'invitations:requests.failed')),
    onSettled: answered,
  })
  const refuse = useMutation({
    mutationFn: (id: string) => signupRequestsApi.refuse(id),
    onSuccess: () => toast.success(t('requests.refused')),
    onError: (e: unknown) => toast.error(apiErrorMessage(e, 'invitations:requests.failed')),
    onSettled: answered,
  })
  const busy = approve.isPending || refuse.isPending

  if (error) return <p role="alert" className="text-sm text-red-600">{t('requests.loadFailed')}</p>
  if (total === 0) return null

  return (
    <Card>
      <section aria-labelledby="signup-requests">
        <div className="px-6 py-4 border-b border-gray-200">
          <h2 id="signup-requests" className="text-base font-semibold text-gray-900">{t('requests.title', { total })}</h2>
          <p className="mt-1 text-sm text-gray-600">{t('requests.help')}</p>
        </div>
        <ul className="divide-y divide-gray-200">
          {requests.map((r) => (
            <li key={r.id} className="flex flex-wrap items-center gap-x-6 gap-y-2 px-6 py-4">
              <div className="min-w-0 flex-1 basis-56">
                <div className="text-sm font-medium text-gray-900 break-all">{r.email}</div>
                {r.name && <div className="text-sm text-gray-500 break-words">{r.name}</div>}
              </div>
              <div className="text-sm text-gray-500">
                {[r.client?.name, t('requests.asked', { date: formatDay(r.created_at) })].filter(Boolean).join(' · ')}
              </div>
              <div className="flex gap-2">
                <Button size="sm" disabled={busy} aria-label={`${t('requests.approve')} ${r.email}`} onClick={() => approve.mutate(r.id)}>
                  {t('requests.approve')}
                </Button>
                <Button size="sm" variant="secondary" disabled={busy} aria-label={`${t('requests.refuse')} ${r.email}`} onClick={() => setRefusing(r)}>
                  {t('requests.refuse')}
                </Button>
              </div>
            </li>
          ))}
        </ul>
        {total > PAGE && <Pagination currentPage={page} totalPages={Math.ceil(total / PAGE)} totalItems={total} itemsPerPage={PAGE} onPageChange={setPage} />}
      </section>
      <ConfirmDialog
        isOpen={!!refusing}
        onClose={() => setRefusing(null)}
        onConfirm={() => refusing && refuse.mutate(refusing.id)}
        title={t('requests.refuseTitle', { email: refusing?.email })}
        message={t('requests.refuseBody')}
        confirmText={t('requests.refuse')}
        isLoading={refuse.isPending}
      />
    </Card>
  )
}

export default SignupRequests
