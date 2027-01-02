import React, { useState } from 'react'
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { Button, Pagination } from '@/components/ui'
import { FindHolder, HolderName, type Holder } from '@/components/applications/FindHolder'
import { apiErrorMessage, applicationsApi, type ApplicationRole } from '@/lib/api'

const PER_PAGE = 20

type Given = Holder & { managersMayAdd?: boolean }

/** One role of an application: what it allows, who was given it, and giving and taking it. */
export const RoleRow: React.FC<{ applicationId: string; role: ApplicationRole }> = ({ applicationId, role }) => {
  const { t } = useTranslation('applications')
  const queryClient = useQueryClient()
  const [giving, setGiving] = useState(false)
  const [page, setPage] = useState(1)
  const called = role.name || role.key

  const given = useQuery({
    queryKey: ['applications', 'assignments', applicationId, role.key, page],
    queryFn: async () =>
      (await applicationsApi.assignments(applicationId, { role: role.key, limit: PER_PAGE, offset: (page - 1) * PER_PAGE })).data,
    placeholderData: keepPreviousData,
  })
  const changed = () => queryClient.invalidateQueries({ queryKey: ['applications'] })

  const give = useMutation({
    // A group given back by Undo is as open to people managers as it was.
    mutationFn: (h: Given) =>
      h.managersMayAdd ? applicationsApi.letManagersAdd(applicationId, role.key, h.id, true) : applicationsApi.give(applicationId, role.key, h.kind, h.id),
    onSuccess: (_res, h) => {
      changed()
      setGiving(false)
      toast.success(t('roles.gave', { name: h.name, role: called }))
    },
    onError: (error) => toast.error(apiErrorMessage(error, 'applications:roles.giveFailed')),
  })
  const letManagers = useMutation({
    mutationFn: ({ group, may }: { group: string; may: boolean }) => applicationsApi.letManagersAdd(applicationId, role.key, group, may),
    onSuccess: changed,
    onError: (error) => toast.error(apiErrorMessage(error, 'applications:roles.managersFailed')),
  })
  const take = useMutation({
    mutationFn: (h: Given) => applicationsApi.take(applicationId, role.key, h.kind, h.id),
    onSuccess: (_res, h) => {
      changed()
      // The last one on a page takes the page with it.
      if (given.data?.assignments.length === 1 && page > 1) setPage(page - 1)
      toast(
        (shown) => (
          <span>
            {t('roles.took', { name: h.name, role: called })}{' '}
            <button
              type="button"
              className="ml-2 font-medium text-indigo-600 hover:underline"
              onClick={() => {
                toast.dismiss(shown.id)
                give.mutate(h)
              }}
            >
              {t('roles.undo')}
            </button>
          </span>
        ),
        { duration: 6000 },
      )
    },
    onError: (error) => toast.error(apiErrorMessage(error, 'applications:roles.takeFailed')),
  })

  const needs = (when: NonNullable<ApplicationRole['permissions']>[number]['when']) =>
    [
      when?.mfa && t('roles.mfa'),
      when?.max_age && (when.max_age % 60 ? t('roles.maxAgeSeconds', { count: when.max_age }) : t('roles.maxAge', { count: when.max_age / 60 })),
      when?.account_kind && t(`roles.kind.${when.account_kind}`),
    ]
      .filter(Boolean)
      .join(', ')

  return (
    <section aria-label={called} className="space-y-3 border-t border-gray-200 px-6 py-4 first:border-t-0">
      <div className="flex items-start justify-between gap-4">
        <div className="min-w-0">
          <h3 className="inline text-sm font-semibold text-gray-900 [overflow-wrap:anywhere]">{called}</h3>{' '}
          <code className="ml-1 rounded bg-gray-200 px-1.5 py-0.5 text-xs [overflow-wrap:anywhere]">{role.key}</code>
          {role.description && <p className="mt-1 text-sm text-gray-500 [overflow-wrap:anywhere]">{role.description}</p>}
        </div>
        <Button variant="secondary" className="shrink-0" aria-label={t('roles.giveLabel', { role: called })} aria-expanded={giving} onClick={() => setGiving(!giving)}>
          {t('roles.give')}
        </Button>
      </div>
      {!!role.permissions?.length && (
        <ul className="flex flex-wrap gap-1.5 text-xs">
          {role.permissions.map((p, i) => (
            <li key={i} className="rounded bg-gray-100 px-2 py-0.5 [overflow-wrap:anywhere]">
              {p.resource} · {p.action}
              {needs(p.when) && <span className="text-amber-800"> · {needs(p.when)}</span>}
            </li>
          ))}
        </ul>
      )}
      {giving && (
        <div>
          <FindHolder applicationId={applicationId} role={role.key} onChoose={(h) => give.mutate(h)} />
          <p className="mt-1 text-xs text-gray-500">{t('roles.groupHelp')}</p>
        </div>
      )}
      {given.error ? (
        <p className="text-sm text-red-600">
          {t('roles.loadFailed')}{' '}
          <button type="button" className="font-medium text-indigo-600 hover:underline" onClick={() => given.refetch()}>
            {t('retry')}
          </button>
        </p>
      ) : given.data?.total === 0 ? (
        <p className="text-sm text-gray-500">{t('roles.nobody')}</p>
      ) : (
        <>
          <ul className="divide-y divide-gray-100 text-sm">
            {given.data?.assignments.map(({ user, group, managers_may_add }) => {
              const h: Given = group
                ? { kind: 'group', id: group.id, name: group.name, managersMayAdd: managers_may_add }
                : { kind: 'user', id: user!.id, name: user!.name || user!.email || user!.id }
              return (
                <li key={h.id} className="flex items-center justify-between gap-3 py-2">
                  <div className="min-w-0">
                    <HolderName kind={h.kind} name={h.name} email={user?.name ? user.email : undefined} suspended={user?.suspended} />
                    {group && (
                      <label className="mt-1 flex items-start gap-2 text-gray-700">
                        <input
                          type="checkbox"
                          className="mt-0.5 rounded border-gray-300 text-indigo-600 focus:ring-indigo-500"
                          aria-label={t('roles.managersLabel', { name: group.name, role: called })}
                          checked={letManagers.isPending && letManagers.variables.group === group.id ? letManagers.variables.may : !!managers_may_add}
                          disabled={letManagers.isPending}
                          onChange={(e) => letManagers.mutate({ group: group.id, may: e.target.checked })}
                        />
                        {t('roles.managers')}
                      </label>
                    )}
                  </div>
                  <button
                    type="button"
                    className="shrink-0 font-medium text-red-700 hover:underline disabled:opacity-50"
                    aria-label={t('roles.takeLabel', { name: h.name, role: called })}
                    disabled={take.isPending}
                    onClick={() => take.mutate(h)}
                  >
                    {t('roles.take')}
                  </button>
                </li>
              )
            })}
          </ul>
          {given.data?.assignments.some((a) => a.group) && <p className="text-xs text-gray-500">{t('roles.managersHelp')}</p>}
        </>
      )}
      {given.data && given.data.total > PER_PAGE && (
        <Pagination
          currentPage={page}
          totalPages={Math.ceil(given.data.total / PER_PAGE)}
          totalItems={given.data.total}
          itemsPerPage={PER_PAGE}
          onPageChange={setPage}
        />
      )}
    </section>
  )
}
