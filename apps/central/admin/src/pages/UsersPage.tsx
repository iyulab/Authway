import React, { useState } from 'react'
import { keepPreviousData, useQuery, useMutation, useQueryClient } from '@tanstack/react-query'
import { Link } from 'react-router'
import toast from 'react-hot-toast'
import { Trans, useTranslation } from 'react-i18next'
import {
  UserIcon,
  PencilIcon,
  TrashIcon,
  MagnifyingGlassIcon,
  CheckCircleIcon,
  XCircleIcon,
  BuildingOfficeIcon,
  ArrowRightStartOnRectangleIcon,
  ClipboardDocumentListIcon,
  NoSymbolIcon,
  ArrowPathIcon,
  UserGroupIcon,
  DevicePhoneMobileIcon,
} from '@heroicons/react/24/outline'
import { apiErrorMessage, usersApi, User } from '@/lib/api'
import { formatDay } from '@/lib/utils'
import { useSettled } from '@/lib/useSettled'
import {
  Button,
  Card,
  Loading,
  EmptyState,
  ConfirmDialog,
  StatusBadge,
  Badge,
  Input,
  Pagination,
} from '@/components/ui'
import { AccountAddressModal, UserFormModal, UserFormData, UserAvatar } from '@/components/users'
import { useTenantStore } from '@/stores/tenant'

const UsersPage: React.FC = () => {
  const { t } = useTranslation('users')
  const queryClient = useQueryClient()
  const pageSize = 10

  // Tenant context
  const { selectedTenant } = useTenantStore()
  const selectedTenantId = selectedTenant?.id || ''

  // State
  const [searchTerm, setSearchTerm] = useState('')
  const [currentPage, setCurrentPage] = useState(1)
  const [showEditModal, setShowEditModal] = useState(false)
  const [showDeleteConfirm, setShowDeleteConfirm] = useState(false)
  const [showSuspendConfirm, setShowSuspendConfirm] = useState(false)
  const [showSessionsConfirm, setShowSessionsConfirm] = useState(false)
  const [showManagerConfirm, setShowManagerConfirm] = useState(false)
  const [showFactorConfirm, setShowFactorConfirm] = useState(false)
  const [showAddress, setShowAddress] = useState(false)
  const [selectedUser, setSelectedUser] = useState<User | null>(null)

  const searched = useSettled(searchTerm.trim())

  // The tenant's users, or those the search finds, a page at a time
  const { data: usersData, isLoading, error, refetch } = useQuery({
    queryKey: ['users', selectedTenantId, searched, currentPage],
    queryFn: () => {
      const page = { limit: pageSize, offset: (currentPage - 1) * pageSize }
      return searched ? usersApi.search({ text: searched, ...page }) : usersApi.list({ ...page, tenant_id: selectedTenantId })
    },
    placeholderData: keepPreviousData,
    enabled: !!selectedTenantId,
    refetchOnMount: 'always',
    refetchOnWindowFocus: false,
  })

  const users = usersData?.data.users || []
  const totalUsers = usersData?.data.total || 0
  const totalPages = Math.ceil(totalUsers / pageSize)

  // Update user mutation
  const updateMutation = useMutation({
    mutationFn: ({ id, data }: { id: string; data: { name?: string; avatar_url?: string } }) =>
      usersApi.update(id, data),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['users'] })
      setShowEditModal(false)
      setSelectedUser(null)
      toast.success(t('toast.updated'))
    },
    onError: (error: unknown) => {
      toast.error(t('toast.updateFailed', { reason: apiErrorMessage(error, 'users:toast.updateFallback') }))
    },
  })

  // Suspending ends the user's sessions and refuses their sign-ins; lifting
  // it lets them sign in again. The account, its links and second factor stay.
  const activeMutation = useMutation({
    mutationFn: ({ id, active }: { id: string; active: boolean }) => usersApi.update(id, { active }),
    onSuccess: (_res, { active }) => {
      queryClient.invalidateQueries({ queryKey: ['users'] })
      setShowSuspendConfirm(false)
      setSelectedUser(null)
      toast.success(active ? t('toast.liftedSuspension') : t('toast.suspended'))
    },
    onError: (error: unknown) => {
      toast.error(apiErrorMessage(error, 'users:toast.suspensionFailed'))
    },
  })

  // For an account someone else may be signed in to: it signs in again at once.
  const sessionsMutation = useMutation({
    mutationFn: (id: string) => usersApi.endSessions(id),
    onSuccess: () => {
      setShowSessionsConfirm(false)
      setSelectedUser(null)
      toast.success(t('toast.sessionsEnded'))
    },
    onError: (error: unknown) => {
      toast.error(apiErrorMessage(error, 'users:toast.sessionsFailed'))
    },
  })

  // A people manager invites, suspends and removes the tenant's other people
  // on the login screens' people page. It gives nothing in this console.
  const managerMutation = useMutation({
    mutationFn: ({ id, manager }: { id: string; manager: boolean }) => usersApi.update(id, { people_manager: manager }),
    onSuccess: (_res, { manager }) => {
      queryClient.invalidateQueries({ queryKey: ['users'] })
      setShowManagerConfirm(false)
      setSelectedUser(null)
      toast.success(manager ? t('toast.managerNamed') : t('toast.managerRemoved'))
    },
    onError: (error: unknown) => {
      toast.error(apiErrorMessage(error, 'users:toast.managerFailed'))
    },
  })

  // For a person who lost their authenticator and recovery codes: the factor
  // goes, their sessions end, and they sign in with the first factor alone.
  const factorMutation = useMutation({
    mutationFn: (id: string) => usersApi.resetSecondFactor(id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['users'] })
      setShowFactorConfirm(false)
      setSelectedUser(null)
      toast.success(t('toast.factorTurnedOff'))
    },
    onError: (error: unknown) => {
      toast.error(apiErrorMessage(error, 'users:toast.factorFailed'))
    },
  })

  // Delete user mutation
  const deleteMutation = useMutation({
    mutationFn: (id: string) => usersApi.delete(id),
    onSuccess: () => {
      queryClient.invalidateQueries({ queryKey: ['users'] })
      setShowDeleteConfirm(false)
      setSelectedUser(null)
      toast.success(t('toast.deleted'))
    },
    onError: (error: unknown) => {
      toast.error(t('toast.deleteFailed', { reason: apiErrorMessage(error, 'users:toast.deleteFallback') }))
    },
  })

  // Handlers
  const handleEdit = (user: User) => {
    setSelectedUser(user)
    setShowEditModal(true)
  }

  const handleDelete = (user: User) => {
    setSelectedUser(user)
    setShowDeleteConfirm(true)
  }

  const handleEditSubmit = (data: UserFormData) => {
    if (selectedUser) {
      updateMutation.mutate({
        id: selectedUser.id,
        data: {
          name: data.name,
          // Empty clears the picture; the API keeps a field that is left out.
          avatar_url: data.avatar_url ?? '',
        },
      })
    }
  }

  const handleDeleteConfirm = () => {
    if (selectedUser) {
      deleteMutation.mutate(selectedUser.id)
    }
  }

  // The provider accounts that sign in to this one; none means password or emailed link. An account
  // that is not a person's signs in in none of these ways: it says what it is.
  const PROVIDER_NAMES = ['google', 'github', 'microsoft', 'apple']
  const getProviderBadge = ({ account_kind: kind = 'person', connections = [] }: User) =>
    kind !== 'person' ? (
      <Badge variant="default" size="sm">{t(`provider.${kind}`)}</Badge>
    ) :
    connections.length === 0 ? (
      <Badge variant="default" size="sm">{t('provider.passwordOrLink')}</Badge>
    ) : (
      <span className="inline-flex gap-1">
        {connections.map((c) => (
          <Badge key={c} variant="info" size="sm">
            {PROVIDER_NAMES.includes(c) ? t(`provider.${c}`) : c}
          </Badge>
        ))}
      </span>
    )

  // Show message if no tenant selected
  if (!selectedTenantId) {
    return (
      <div className="space-y-6">
        <div>
          <h1 className="text-2xl font-bold text-gray-900">{t('title')}</h1>
          <p className="mt-2 text-sm text-gray-700">
            {t('subtitle')}
          </p>
        </div>
        <Card className="p-8">
          <EmptyState
            icon={<BuildingOfficeIcon className="h-12 w-12" />}
            title={t('noTenant')}
            description={t('noTenantHelp')}
          />
        </Card>
      </div>
    )
  }

  if (isLoading) {
    return <Loading message={t('loading')} />
  }

  if (error) {
    return (
      <div className="text-center py-12">
        <p className="text-red-600">{t('loadFailed')}</p>
        <Button className="mt-4" onClick={() => refetch()}>
          {t('retry')}
        </Button>
      </div>
    )
  }

  return (
    <div className="space-y-6">
      {/* Header */}
      <div className="sm:flex sm:items-center sm:justify-between">
        <div>
          <h1 className="text-2xl font-bold text-gray-900">{t('title')}</h1>
          <p className="mt-2 text-sm text-gray-700">
            <Trans
              t={t}
              i18nKey="count"
              values={{ count: totalUsers, name: selectedTenant?.name }}
              components={{ tenant: <span className="font-medium" /> }}
            />
          </p>
        </div>
      </div>

      {/* Search */}
      <Card className="p-4">
        <div className="relative">
          <MagnifyingGlassIcon className="absolute left-3 top-1/2 transform -translate-y-1/2 h-5 w-5 text-gray-400" />
          <Input
            type="text"
            placeholder={t('search')}
            value={searchTerm}
            aria-label={t('search')}
            onChange={(e) => {
              setSearchTerm(e.target.value)
              setCurrentPage(1)
            }}
            className="pl-10"
          />
        </div>
      </Card>

      {/* Users Table */}
      <Card>
        <div className="overflow-x-auto">
          <table className="min-w-full divide-y divide-gray-200">
            <thead className="bg-gray-50">
              <tr>
                <th className="whitespace-nowrap px-4 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                  {t('columns.user')}
                </th>
                <th className="whitespace-nowrap px-4 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                  {t('columns.provider')}
                </th>
                <th className="whitespace-nowrap px-4 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                  {t('columns.status')}
                </th>
                <th className="whitespace-nowrap px-4 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                  {t('columns.emailVerified')}
                </th>
                <th className="whitespace-nowrap px-4 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                  {t('columns.lastLogin')}
                </th>
                <th className="whitespace-nowrap px-4 py-3 text-left text-xs font-medium text-gray-500 uppercase tracking-wider">
                  {t('columns.created')}
                </th>
                <th className="relative px-4 py-3">
                  <span className="sr-only">{t('columns.actions')}</span>
                </th>
              </tr>
            </thead>
            <tbody className="bg-white divide-y divide-gray-200">
              {users.length === 0 ? (
                <tr>
                  <td colSpan={7} className="px-6 py-12">
                    <EmptyState
                      icon={<UserIcon className="h-12 w-12" />}
                      title={searched ? t('empty.noResults') : t('empty.noUsers')}
                      description={searched ? t('empty.tryDifferent') : t('empty.willAppear')}
                    />
                  </td>
                </tr>
              ) : (
                users.map((user: User) => (
                  <tr key={user.id} className="hover:bg-gray-50">
                    <td className="px-4 py-4 whitespace-nowrap">
                      <div className="flex items-center">
                        <UserAvatar
                          name={user.name}
                          email={user.email}
                          avatarUrl={user.avatar_url}
                        />
                        <div className="ml-4">
                          <div className="text-sm font-medium text-gray-900">
                            {user.name || t('unnamed')}
                            {user.people_manager && (
                              <Badge variant="info" className="ml-2">
                                {t('peopleManager')}
                              </Badge>
                            )}
                          </div>
                          <div className="text-sm text-gray-500">{user.email}</div>
                        </div>
                      </div>
                    </td>
                    <td className="px-4 py-4 whitespace-nowrap">
                      {getProviderBadge(user)}
                    </td>
                    <td className="px-4 py-4 whitespace-nowrap">
                      <StatusBadge
                        active={user.active}
                        activeText={t('status.active')}
                        inactiveText={t('status.suspended')}
                      />
                    </td>
                    <td className="px-4 py-4 whitespace-nowrap">
                      {user.email_verified ? (
                        <span className="flex items-center text-sm text-green-600">
                          <CheckCircleIcon className="h-5 w-5 mr-1" />
                          {t('verified')}
                        </span>
                      ) : (
                        <span className="flex items-center text-sm text-red-600">
                          <XCircleIcon className="h-5 w-5 mr-1" />
                          {t('notVerified')}
                        </span>
                      )}
                    </td>
                    <td className="px-4 py-4 whitespace-nowrap text-sm text-gray-500">
                      {user.last_login_at ? formatDay(user.last_login_at) : t('never')}
                    </td>
                    <td className="px-4 py-4 whitespace-nowrap text-sm text-gray-500">
                      {formatDay(user.created_at)}
                    </td>
                    <td className="px-4 py-4 whitespace-nowrap text-right text-sm font-medium">
                      <div className="flex items-center justify-end space-x-2">
                        <button
                          onClick={() => handleEdit(user)}
                          className="text-indigo-600 hover:text-indigo-900"
                          title={t('action.edit')}
                        >
                          <PencilIcon className="h-5 w-5" />
                        </button>
                        <Link
                          to={`/audit-logs?user=${encodeURIComponent(user.id)}`}
                          className="text-gray-400 hover:text-gray-700"
                          title={t('action.records')}
                          aria-label={t('action.recordsLabel', { email: user.email })}
                        >
                          <ClipboardDocumentListIcon className="h-5 w-5" />
                        </Link>
                        {(user.account_kind ?? 'person') === 'person' && (
                          <button
                            onClick={() => {
                              setSelectedUser(user)
                              setShowManagerConfirm(true)
                            }}
                            className={user.people_manager ? 'text-indigo-600 hover:text-indigo-900' : 'text-gray-400 hover:text-gray-700'}
                            title={user.people_manager ? t('action.unnameManager') : t('action.nameManager')}
                            aria-label={t(user.people_manager ? 'action.unnameManagerLabel' : 'action.nameManagerLabel', { email: user.email })}
                          >
                            <UserGroupIcon className="h-5 w-5" />
                          </button>
                        )}
                        {user.totp_enabled && (
                          <button
                            onClick={() => {
                              setSelectedUser(user)
                              setShowFactorConfirm(true)
                            }}
                            className="text-amber-600 hover:text-amber-900"
                            title={t('action.turnOffFactor')}
                            aria-label={t('action.turnOffFactorLabel', { email: user.email })}
                          >
                            <DevicePhoneMobileIcon className="h-5 w-5" />
                          </button>
                        )}
                        {user.active && (
                          <button
                            onClick={() => {
                              setSelectedUser(user)
                              setShowSessionsConfirm(true)
                            }}
                            className="text-amber-600 hover:text-amber-900"
                            title={t('action.endSessions')}
                            aria-label={t('action.endSessionsLabel', { email: user.email })}
                          >
                            <ArrowRightStartOnRectangleIcon className="h-5 w-5" />
                          </button>
                        )}
                        {user.active ? (
                          <button
                            onClick={() => {
                              setSelectedUser(user)
                              setShowSuspendConfirm(true)
                            }}
                            className="text-amber-600 hover:text-amber-900"
                            title={t('action.suspend')}
                            aria-label={t('action.suspendLabel', { email: user.email })}
                          >
                            <NoSymbolIcon className="h-5 w-5" />
                          </button>
                        ) : (
                          <button
                            onClick={() => activeMutation.mutate({ id: user.id, active: true })}
                            className="text-green-600 hover:text-green-900"
                            title={t('action.lift')}
                            aria-label={t('action.liftLabel', { email: user.email })}
                          >
                            <ArrowPathIcon className="h-5 w-5" />
                          </button>
                        )}
                        <button
                          onClick={() => handleDelete(user)}
                          className="text-red-600 hover:text-red-900"
                          title={t('action.delete')}
                        >
                          <TrashIcon className="h-5 w-5" />
                        </button>
                      </div>
                    </td>
                  </tr>
                ))
              )}
            </tbody>
          </table>
        </div>

        {/* Pagination */}
        {totalPages > 1 && (
          <Pagination
            currentPage={currentPage}
            totalPages={totalPages}
            totalItems={totalUsers}
            itemsPerPage={pageSize}
            onPageChange={setCurrentPage}
          />
        )}
      </Card>

      {/* Edit Modal */}
      {selectedUser && (
        <UserFormModal
          isOpen={showEditModal}
          onClose={() => {
            setShowEditModal(false)
            setSelectedUser(null)
          }}
          onSubmit={handleEditSubmit}
          user={selectedUser}
          // A test account's address is part of its description.
          onChangeAddress={
            selectedUser.account_kind === 'test'
              ? undefined
              : () => {
                  setShowEditModal(false)
                  setShowAddress(true)
                }
          }
          isSubmitting={updateMutation.isPending}
        />
      )}

      {/* The account's address */}
      {selectedUser && showAddress && (
        <AccountAddressModal
          user={selectedUser}
          onClose={() => {
            setShowAddress(false)
            setSelectedUser(null)
          }}
        />
      )}

      {/* Suspend Confirmation */}
      <ConfirmDialog
        isOpen={showSuspendConfirm}
        onClose={() => {
          setShowSuspendConfirm(false)
          setSelectedUser(null)
        }}
        onConfirm={() => selectedUser && activeMutation.mutate({ id: selectedUser.id, active: false })}
        title={t('suspendConfirm.title')}
        message={t('suspendConfirm.message', { email: selectedUser?.email })}
        confirmText={t('suspendConfirm.confirm')}
        variant="danger"
        isLoading={activeMutation.isPending}
      />

      {/* Sign Out Everywhere Confirmation */}
      <ConfirmDialog
        isOpen={showSessionsConfirm}
        onClose={() => {
          setShowSessionsConfirm(false)
          setSelectedUser(null)
        }}
        onConfirm={() => selectedUser && sessionsMutation.mutate(selectedUser.id)}
        title={t('sessionsConfirm.title')}
        message={t('sessionsConfirm.message', { email: selectedUser?.email })}
        confirmText={t('sessionsConfirm.confirm')}
        variant="danger"
        isLoading={sessionsMutation.isPending}
      />

      {/* People Manager Confirmation */}
      <ConfirmDialog
        isOpen={showManagerConfirm}
        onClose={() => {
          setShowManagerConfirm(false)
          setSelectedUser(null)
        }}
        onConfirm={() => selectedUser && managerMutation.mutate({ id: selectedUser.id, manager: !selectedUser.people_manager })}
        title={selectedUser?.people_manager ? t('managerConfirm.removeTitle') : t('managerConfirm.nameTitle')}
        message={t(selectedUser?.people_manager ? 'managerConfirm.removeMessage' : 'managerConfirm.nameMessage', { email: selectedUser?.email })}
        confirmText={selectedUser?.people_manager ? t('managerConfirm.remove') : t('managerConfirm.name')}
        variant="info"
        isLoading={managerMutation.isPending}
      />

      {/* Lost Second Factor Confirmation */}
      <ConfirmDialog
        isOpen={showFactorConfirm}
        onClose={() => {
          setShowFactorConfirm(false)
          setSelectedUser(null)
        }}
        onConfirm={() => selectedUser && factorMutation.mutate(selectedUser.id)}
        title={t('factorConfirm.title')}
        message={t('factorConfirm.message', { email: selectedUser?.email })}
        confirmText={t('factorConfirm.confirm')}
        variant="danger"
        isLoading={factorMutation.isPending}
      />

      {/* Delete Confirmation */}
      <ConfirmDialog
        isOpen={showDeleteConfirm}
        onClose={() => {
          setShowDeleteConfirm(false)
          setSelectedUser(null)
        }}
        onConfirm={handleDeleteConfirm}
        title={t('deleteConfirm.title')}
        message={t('deleteConfirm.message', { email: selectedUser?.email })}
        confirmText={t('deleteConfirm.confirm')}
        variant="danger"
        isLoading={deleteMutation.isPending}
      />
    </div>
  )
}

export default UsersPage
