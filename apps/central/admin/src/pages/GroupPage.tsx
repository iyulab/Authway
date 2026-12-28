import React, { useState } from 'react'
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import { Link, useNavigate, useParams } from 'react-router'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { Button, Card, ConfirmDialog, EmptyState, Loading, Pagination } from '@/components/ui'
import { HeldRolesList } from '@/components/applications/HeldRolesList'
import { AddPerson } from '@/components/groups/AddPerson'
import { GroupFormModal } from '@/components/groups/GroupFormModal'
import { apiErrorMessage, groupsApi } from '@/lib/api'
import { formatDay } from '@/lib/utils'
import { useTenantStore } from '@/stores/tenant'

const PER_PAGE = 20

/** One group: what it is called, the id applications know it by, and who is in it. */
const GroupPage: React.FC = () => {
  const { t } = useTranslation('groups')
  const { groupId = '' } = useParams()
  const navigate = useNavigate()
  const queryClient = useQueryClient()
  const tenantId = useTenantStore((s) => s.selectedTenant?.id)
  const [page, setPage] = useState(1)
  const [open, setOpen] = useState<'edit' | 'delete' | null>(null)

  const group = useQuery({
    queryKey: ['groups', tenantId, 'one', groupId],
    queryFn: async () => (await groupsApi.get(groupId)).data,
    retry: false,
  })
  const members = useQuery({
    queryKey: ['groups', tenantId, 'members', groupId, page],
    queryFn: async () => (await groupsApi.members(groupId, { limit: PER_PAGE, offset: (page - 1) * PER_PAGE })).data,
    enabled: !!group.data,
    placeholderData: keepPreviousData,
  })

  const changed = () => queryClient.invalidateQueries({ queryKey: ['groups'] })

  const add = useMutation({
    mutationFn: ({ id }: { id: string; name: string }) => groupsApi.add(groupId, id),
    onSuccess: (_res, { name }) => {
      changed()
      toast.success(t('page.added', { name }))
    },
    onError: (error) => toast.error(apiErrorMessage(error, 'groups:page.addFailed')),
  })
  const remove = useMutation({
    mutationFn: ({ id }: { id: string; name: string }) => groupsApi.remove(groupId, id),
    onSuccess: (_res, person) => {
      changed()
      // The last one on a page takes the page with them.
      if (members.data?.members.length === 1 && page > 1) setPage(page - 1)
      toast(
        (shown) => (
          <span>
            {t('page.removed', { name: person.name })}{' '}
            <button
              type="button"
              className="ml-2 font-medium text-indigo-600 hover:underline"
              onClick={() => {
                toast.dismiss(shown.id)
                add.mutate(person)
              }}
            >
              {t('page.undo')}
            </button>
          </span>
        ),
        { duration: 6000 }
      )
    },
    onError: (error) => toast.error(apiErrorMessage(error, 'groups:page.removeFailed')),
  })
  const drop = useMutation({
    mutationFn: () => groupsApi.delete(groupId),
    onSuccess: () => {
      navigate('/groups')
      changed()
      toast.success(t('remove.done'))
    },
    onError: (error) => toast.error(apiErrorMessage(error, 'groups:remove.failed')),
  })

  const copy = async () => {
    try {
      await navigator.clipboard.writeText(groupId)
      toast.success(t('page.copied'))
    } catch {
      toast.error(t('page.copyFailed'))
    }
  }

  const back = (
    <Link to="/groups" className="text-sm font-medium text-indigo-600 hover:underline">
      ← {t('page.back')}
    </Link>
  )

  if (group.isLoading) return <Loading message={t('loading')} />
  if (!group.data) {
    const status = (group.error as { response?: { status?: number } } | null)?.response?.status
    return (
      <div className="space-y-6">
        {back}
        <div className="py-12 text-center">
          <p className="text-red-600">{status === 404 ? t('page.gone') : t('loadFailed')}</p>
          {status !== 404 && (
            <Button className="mt-4" onClick={() => group.refetch()}>
              {t('retry')}
            </Button>
          )}
        </div>
      </div>
    )
  }

  const { name, description, member_count } = group.data
  return (
    <div className="space-y-6">
      {back}
      <div className="flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between">
        <div className="min-w-0">
          <h1 className="text-2xl font-bold text-gray-900 [overflow-wrap:anywhere]">{name}</h1>
          {description && <p className="mt-1 text-sm text-gray-700 [overflow-wrap:anywhere]">{description}</p>}
          <p className="mt-2 flex flex-wrap items-center gap-2 text-sm">
            <code className="rounded bg-gray-200 px-1.5 py-0.5 text-xs [overflow-wrap:anywhere]">{groupId}</code>
            <button type="button" className="font-medium text-indigo-600 hover:underline" onClick={copy}>
              {t('page.copyId')}
            </button>
          </p>
          <p className="mt-1 text-xs text-gray-500">{t('page.idHelp')}</p>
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

      <HeldRolesList
        of="group"
        id={groupId}
        heading={
          <>
            <h2 className="text-sm font-semibold text-gray-900">{t('page.carries')}</h2>
            <p className="text-xs text-gray-500">{t('page.carriesHelp')}</p>
          </>
        }
      />

      <Card>
        <div className="border-b border-gray-200 p-4">
          <AddPerson groupId={groupId} onAdd={(p) => add.mutate({ id: p.id, name: p.name || p.email })} />
        </div>
        {members.isLoading ? (
          <Loading message={t('loading')} />
        ) : members.error || !members.data ? (
          <div className="py-12 text-center">
            <p className="text-red-600">{t('loadFailed')}</p>
            <Button className="mt-4" onClick={() => members.refetch()}>
              {t('retry')}
            </Button>
          </div>
        ) : members.data.members.length === 0 ? (
          <EmptyState title={t('page.none')} description={t('page.noneHelp')} />
        ) : (
          <table className="min-w-full divide-y divide-gray-200">
            <thead className="bg-gray-50 text-left text-xs font-medium tracking-wider text-gray-500">
              <tr>
                <th className="px-6 py-3">{t('page.people', { count: members.data.total })}</th>
                <th className="hidden px-6 py-3 sm:table-cell">{t('columns.added')}</th>
                <th className="px-6 py-3">
                  <span className="sr-only">{t('columns.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody className="divide-y divide-gray-200 text-sm">
              {members.data.members.map((m) => {
                const called = m.name || m.email || m.id
                return (
                  <tr key={m.id}>
                    <td className="px-6 py-4 [overflow-wrap:anywhere]">
                      <div className="font-medium text-gray-900">
                        {called}
                        {m.suspended && <span className="ml-2 font-normal text-gray-500">· {t('page.suspended')}</span>}
                      </div>
                      {m.name && <div className="text-gray-500">{m.email}</div>}
                    </td>
                    <td className="hidden px-6 py-4 text-gray-500 sm:table-cell">{formatDay(m.added_at)}</td>
                    <td className="px-6 py-4 text-right">
                      <button
                        type="button"
                        className="font-medium text-red-700 hover:underline disabled:opacity-50"
                        aria-label={t('page.removeLabel', { name: called })}
                        disabled={remove.isPending}
                        onClick={() => remove.mutate({ id: m.id, name: called })}
                      >
                        {t('page.remove')}
                      </button>
                    </td>
                  </tr>
                )
              })}
            </tbody>
          </table>
        )}
        {members.data && members.data.total > PER_PAGE && (
          <Pagination
            currentPage={page}
            totalPages={Math.ceil(members.data.total / PER_PAGE)}
            totalItems={members.data.total}
            itemsPerPage={PER_PAGE}
            onPageChange={setPage}
          />
        )}
      </Card>

      {open === 'edit' && <GroupFormModal group={group.data} onClose={() => setOpen(null)} onSaved={() => setOpen(null)} />}
      <ConfirmDialog
        isOpen={open === 'delete'}
        onClose={() => setOpen(null)}
        onConfirm={() => drop.mutate()}
        title={t('remove.title', { name })}
        message={t('remove.message', { count: member_count })}
        confirmText={t('remove.confirm')}
        cancelText={t('form.cancel')}
        isLoading={drop.isPending}
      />
    </div>
  )
}

export default GroupPage
