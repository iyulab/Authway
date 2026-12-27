import React, { useState } from 'react'
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query'
import toast from 'react-hot-toast'
import { useTranslation } from 'react-i18next'
import { Button, Input, Loading, Modal } from '@/components/ui'
import { apiErrorMessage, usersApi, type User } from '@/lib/api'
import { formatDay } from '@/lib/utils'

export interface AccountAddressModalProps {
  user: User
  onClose: () => void
}

/**
 * The address of an account. A person's is only proposed here: they finish the
 * change on the account screen. An automation account has nobody to ask and has
 * it at once.
 */
export const AccountAddressModal: React.FC<AccountAddressModalProps> = ({ user, onClose }) => {
  const { t } = useTranslation('users')
  const queryClient = useQueryClient()
  const [email, setEmail] = useState('')
  const person = (user.account_kind ?? 'person') === 'person'

  const queryKey = ['users', user.id, 'address']
  const { data, isLoading, error } = useQuery({ queryKey, queryFn: async () => (await usersApi.address(user.id)).data })
  const refresh = () => queryClient.invalidateQueries({ queryKey: ['users'] })

  const start = useMutation({
    mutationFn: async () => (await usersApi.changeAddress(user.id, email.trim())).data,
    onSuccess: (now) => {
      queryClient.setQueryData(queryKey, now)
      void refresh()
      setEmail('')
      toast.success(person ? t('address.proposedToast') : t('address.changedToast'))
    },
  })
  const withdraw = useMutation({
    mutationFn: () => usersApi.withdrawAddress(user.id),
    onSuccess: refresh,
    onError: (e: unknown) => toast.error(apiErrorMessage(e, 'users:address.failed', 'users:address.refusals')),
  })
  const release = useMutation({
    mutationFn: (held: string) => usersApi.releaseAddress(user.id, held),
    onSuccess: () => {
      toast.success(t('address.releasedToast'))
      return refresh()
    },
    onError: (e: unknown) => toast.error(apiErrorMessage(e, 'users:address.failed', 'users:address.refusals')),
  })

  return (
    <Modal isOpen onClose={onClose} title={t('address.title')}>
      {isLoading ? (
        <Loading />
      ) : !data ? (
        <p role="alert" className="text-sm text-red-600">
          {apiErrorMessage(error, 'users:address.loadFailed')}
        </p>
      ) : (
        <div className="space-y-5">
          <p className="text-sm text-gray-700">
            {t('address.now')} <strong className="text-gray-900 break-all">{data.email}</strong>
          </p>

          {data.proposed && (
            <div className="rounded-md bg-amber-50 p-3 text-sm text-amber-900">
              <p>{t('address.waiting', { email: data.proposed.email, day: formatDay(data.proposed.expires_at) })}</p>
              <Button type="button" size="sm" variant="secondary" className="mt-2" isLoading={withdraw.isPending} onClick={() => withdraw.mutate()}>
                {t('address.withdraw')}
              </Button>
            </div>
          )}

          <form
            className="space-y-3"
            noValidate
            onSubmit={(e) => {
              e.preventDefault()
              if (email.trim()) start.mutate()
            }}
          >
            <Input
              label={t('address.new')}
              type="email"
              value={email}
              maxLength={255}
              autoComplete="off"
              autoFocus
              onChange={(e) => {
                setEmail(e.target.value)
                start.reset()
              }}
              error={start.error ? apiErrorMessage(start.error, 'users:address.failed', 'users:address.refusals') : undefined}
              helperText={person ? t('address.personHelp') : t('address.programHelp')}
            />
            <div className="flex justify-end gap-3">
              <Button type="button" variant="secondary" onClick={onClose}>
                {t('address.close')}
              </Button>
              <Button type="submit" isLoading={start.isPending} disabled={!email.trim()}>
                {person ? t('address.propose') : t('address.change')}
              </Button>
            </div>
          </form>

          {data.held.length > 0 && (
            <div className="border-t border-gray-200 pt-4">
              <h4 className="text-sm font-medium text-gray-900">{t('address.held')}</h4>
              <p className="mt-1 text-sm text-gray-500">{t('address.heldHelp')}</p>
              <ul className="mt-2 divide-y divide-gray-100">
                {data.held.map((a) => (
                  <li key={a.id} className="flex items-center justify-between gap-3 py-2 text-sm">
                    <span className="min-w-0">
                      <span className="block break-all text-gray-900">{a.email}</span>
                      <span className="text-gray-500">
                        {t(a.undoable ? 'address.undoableUntil' : 'address.heldUntil', { day: formatDay(a.held_until) })}
                      </span>
                    </span>
                    {!a.undoable && (
                      <Button
                        type="button"
                        size="sm"
                        variant="secondary"
                        aria-label={t('address.releaseLabel', { email: a.email })}
                        isLoading={release.isPending && release.variables === a.id}
                        onClick={() => release.mutate(a.id)}
                      >
                        {t('address.release')}
                      </Button>
                    )}
                  </li>
                ))}
              </ul>
            </div>
          )}
        </div>
      )}
    </Modal>
  )
}

export default AccountAddressModal
